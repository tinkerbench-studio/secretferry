// Package github writes to GitHub: Actions environment secrets and Dependabot secrets, which
// GitHub takes in and never gives out, and a repository's deploy keys.
package github

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/crypto/nacl/box"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

const defaultBase = "https://api.github.com"

// perPage is the most keys the API returns in one page.
const perPage = 100

// FromCLI names the place ResolveToken got a token when the environment had none.
const FromCLI = "gh auth token"

// ResolveToken is GH_TOKEN, else GITHUB_TOKEN, else the login of the gh CLI. from says which.
func ResolveToken(getenv func(string) string, cli func() (string, error)) (token, from string, err error) {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token = strings.TrimSpace(getenv(name)); token != "" {
			return token, name, nil
		}
	}
	if cli != nil {
		if out, err := cli(); err == nil {
			if token = strings.TrimSpace(out); token != "" {
				return token, FromCLI, nil
			}
		}
	}
	return "", "", ferry.Errorf("No GitHub token: set GH_TOKEN, or sign in with `gh auth login`.")
}

// CLIAuthToken asks the gh CLI for the token it is signed in with.
func CLIAuthToken() (string, error) {
	path, err := exec.LookPath("gh")
	if err != nil {
		return "", err
	}
	out, err := exec.Command(path, "auth", "token", "--hostname", "github.com").Output() //nolint:gosec // the gh the user has on their PATH, run with fixed arguments
	return string(out), err
}

// Repo is one repository, as one token.
type Repo struct {
	HTTP    *http.Client
	BaseURL string
	Token   string
	// Name is "owner/name".
	Name string
}

// New makes a Repo for the real API.
func New(token, name string) *Repo {
	return &Repo{HTTP: http.DefaultClient, BaseURL: defaultBase, Token: token, Name: name}
}

// DeployKey is a deploy key as the repository lists it.
type DeployKey struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	// Key is the public key, as an authorized_keys line without a comment.
	Key      string `json:"key"`
	ReadOnly bool   `json:"read_only"`
}

// SealingKey is an environment's or Dependabot's public key: a secret is encrypted to it before it is sent.
type SealingKey struct {
	id  string
	key [32]byte
}

func environmentPath(environment string) string {
	return "/environments/" + url.PathEscape(environment) + "/secrets"
}

// MaxSecretBytes is the largest value GitHub takes for a secret.
const MaxSecretBytes = 48 * 1024

const dependabotPath = "/dependabot/secrets"

// SealingKey reads the environment's public key. It changes nothing, and fails if the
// environment does not exist or the token may not use its secrets.
func (r *Repo) SealingKey(ctx context.Context, environment string) (SealingKey, error) {
	status, sealing, err := r.publicKey(ctx, environmentPath(environment), fmt.Sprintf("the environment %q", environment))
	if status == http.StatusNotFound {
		return SealingKey{}, ferry.Errorf("GitHub has no environment %q in %s, or the token cannot see it. Create the environment under Settings, Environments first.", environment, r.Name)
	}
	return sealing, err
}

// DependabotSealingKey reads the repository's Dependabot public key. It changes nothing.
func (r *Repo) DependabotSealingKey(ctx context.Context) (SealingKey, error) {
	_, sealing, err := r.publicKey(ctx, dependabotPath, "Dependabot")
	return sealing, err
}

func (r *Repo) publicKey(ctx context.Context, secrets, whose string) (int, SealingKey, error) {
	var out struct {
		KeyID string `json:"key_id"`
		Key   string `json:"key"`
	}
	status, err := r.call(ctx, http.MethodGet, secrets+"/public-key", nil, &out)
	if err != nil {
		return status, SealingKey{}, err
	}
	raw, err := base64.StdEncoding.DecodeString(out.Key)
	if err != nil || len(raw) != 32 || out.KeyID == "" {
		return status, SealingKey{}, ferry.Errorf("GitHub's public key for %s is not one this can encrypt to.", whose)
	}
	sealing := SealingKey{id: out.KeyID}
	copy(sealing.key[:], raw)
	return status, sealing, nil
}

// HasSecret reports whether the environment has a secret of this name. GitHub never shows its value.
func (r *Repo) HasSecret(ctx context.Context, environment, name string) (bool, error) {
	return r.hasSecret(ctx, environmentPath(environment), name)
}

// HasDependabotSecret reports whether the repository has a Dependabot secret of this name.
func (r *Repo) HasDependabotSecret(ctx context.Context, name string) (bool, error) {
	return r.hasSecret(ctx, dependabotPath, name)
}

func (r *Repo) hasSecret(ctx context.Context, secrets, name string) (bool, error) {
	status, err := r.call(ctx, http.MethodGet, secrets+"/"+url.PathEscape(name), nil, nil)
	if status == http.StatusNotFound {
		return false, nil
	}
	return err == nil, err
}

// SetSecret creates or replaces an environment secret. The value is encrypted here, to the
// environment's key, and only the encrypted form is sent. Carriage returns are removed
// first: a key or script with Windows line endings does not load on a runner.
func (r *Repo) SetSecret(ctx context.Context, environment, name, value string, sealing SealingKey) error {
	return r.putSecret(ctx, environmentPath(environment), name, strings.ReplaceAll(value, "\r", ""), sealing)
}

// SetDependabotSecret creates or replaces a Dependabot secret with the value as it is. Only the
// encrypted form is sent, and the value is removed from any error all the same.
func (r *Repo) SetDependabotSecret(ctx context.Context, name, value string, sealing SealingKey) error {
	if err := r.putSecret(ctx, dependabotPath, name, value, sealing); err != nil {
		return ferry.Errorf("%s", redact(err.Error(), value))
	}
	return nil
}

// redact takes the value out of a message, as it is and JSON-escaped.
func redact(text, value string) string {
	if value == "" {
		return text
	}
	text = strings.ReplaceAll(text, value, "[redacted]")
	if quoted, err := json.Marshal(value); err == nil && len(quoted) > 2 {
		text = strings.ReplaceAll(text, string(quoted[1:len(quoted)-1]), "[redacted]")
	}
	return text
}

func (r *Repo) putSecret(ctx context.Context, secrets, name, value string, sealing SealingKey) error {
	sealed, err := box.SealAnonymous(nil, []byte(value), &sealing.key, rand.Reader)
	if err != nil {
		return ferry.Errorf("could not encrypt the secret")
	}
	body := map[string]string{"encrypted_value": base64.StdEncoding.EncodeToString(sealed), "key_id": sealing.id}
	_, err = r.call(ctx, http.MethodPut, secrets+"/"+url.PathEscape(name), body, nil)
	return err
}

// DeployKeys lists every deploy key of the repository.
func (r *Repo) DeployKeys(ctx context.Context) ([]DeployKey, error) {
	var all []DeployKey
	for page := 1; ; page++ {
		var keys []DeployKey
		if _, err := r.call(ctx, http.MethodGet, "/keys?per_page="+strconv.Itoa(perPage)+"&page="+strconv.Itoa(page), nil, &keys); err != nil {
			return nil, err
		}
		all = append(all, keys...)
		if len(keys) < perPage {
			return all, nil
		}
	}
}

// AddDeployKey registers a public key on the repository.
func (r *Repo) AddDeployKey(ctx context.Context, title, publicKey string, readOnly bool) error {
	body := map[string]any{"title": title, "key": publicKey, "read_only": readOnly}
	_, err := r.call(ctx, http.MethodPost, "/keys", body, nil)
	return err
}

// DeleteDeployKey removes a deploy key. One that is already gone is not an error.
func (r *Repo) DeleteDeployKey(ctx context.Context, id int64) error {
	status, err := r.call(ctx, http.MethodDelete, "/keys/"+strconv.FormatInt(id, 10), nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

// call makes one request. No body it is given holds a secret in the clear, so GitHub's
// messages, which may repeat what was sent, are safe to show.
func (r *Repo) call(ctx context.Context, method, path string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, ferry.Errorf("could not encode the request")
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.BaseURL+"/repos/"+r.Name+path, reader)
	if err != nil {
		return 0, ferry.Errorf("could not build the request")
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.HTTP.Do(req)
	if err != nil {
		// The error is not quoted: all it could add is the address.
		return 0, ferry.Errorf("The GitHub API could not be reached.")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, ferry.Errorf("The GitHub API could not be reached.")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, r.apiError(resp.StatusCode, path, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, ferry.Errorf("The GitHub API answered %d with something that is not the JSON expected.", resp.StatusCode)
		}
	}
	return resp.StatusCode, nil
}

// DependabotPermission is what a token needs for Dependabot secrets.
const DependabotPermission = "the repo scope, or for a fine-grained token the repository permission Dependabot secrets, read and write"

func (r *Repo) apiError(status int, path string, raw []byte) error {
	var answer struct {
		Message string `json:"message"`
		Errors  []any  `json:"errors"`
	}
	_ = json.Unmarshal(raw, &answer) // an answer that is not JSON has no message to show
	messages := []string{}
	if answer.Message != "" {
		messages = append(messages, answer.Message)
	}
	for _, e := range answer.Errors {
		if fields, ok := e.(map[string]any); ok {
			if m, ok := fields["message"].(string); ok && m != "" {
				messages = append(messages, m)
			}
		}
	}
	text := "The GitHub API answered " + strconv.Itoa(status)
	if len(messages) > 0 {
		text += ": " + strings.Join(messages, "; ")
	}
	text = strings.TrimSuffix(text, ".") + "."
	if status == 401 || status == 403 || status == 404 {
		if strings.HasPrefix(path, dependabotPath) {
			text += " The token needs access to " + r.Name + ": " + DependabotPermission + "."
		} else {
			text += " The token needs admin access to " + r.Name + ": the repo scope, or for a fine-grained token Administration and Environments, both read and write."
		}
	}
	if r.Token != "" {
		text = strings.ReplaceAll(text, r.Token, "[redacted]")
	}
	return ferry.Errorf("%s", text)
}
