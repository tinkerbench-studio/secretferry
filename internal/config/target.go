package config

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// The target types a secret can name. A secret with no target goes to Cloudflare Secrets Store.
const (
	// TargetGitHub writes the secret to GitHub.
	TargetGitHub = "github"
	// TargetEnv writes it nowhere: `run` gives it to a command as an environment variable.
	TargetEnv = "env"
)

// The places on GitHub a secret can go.
const (
	// StoreActions is Actions secrets: an environment's, or with no environment the repository's.
	StoreActions = "actions"
	// StoreDependabot is the repository's Dependabot secrets.
	StoreDependabot = "dependabot"
)

// GitHubStores lists every GitHub store, for messages.
var GitHubStores = []string{StoreActions, StoreDependabot}

// Target is where a secret goes when that is not Cloudflare.
type Target struct {
	// Type is TargetGitHub or TargetEnv.
	Type string `json:"type"`
	// Repository is "owner/name".
	Repository string `json:"repository"`
	// Store is one of GitHubStores.
	Store string `json:"store"`
	// Environment is the Actions environment, for StoreActions only. Empty means the secret is
	// the repository's own.
	Environment string `json:"environment"`
	// Secret is the name the secret has on GitHub.
	Secret string `json:"secret"`
	// Scopes are the scopes of the classic personal access token that is the secret's value.
	// The page that makes such a token is built from them, in place of a createUrl.
	Scopes []string `json:"scopes"`
	// Variable is the environment variable a command is given the value in, for TargetEnv only.
	Variable string `json:"variable"`

	// emptyEnvironment and nullEnvironment record an "environment" written as "" or null. A
	// repository secret is asked for only by leaving the field out, so both are refused.
	emptyEnvironment bool
	nullEnvironment  bool
}

// plainTarget is Target without its UnmarshalJSON, and targetFile is a target as the file
// writes it: a raw environment keeps null apart from a field left out.
type (
	plainTarget Target
	targetFile  struct {
		*plainTarget
		Environment json.RawMessage `json:"environment"`
	}
)

// UnmarshalJSON tells an environment written as "" or null from one left out. Unknown fields
// are refused, as everywhere in the file.
func (t *Target) UnmarshalJSON(data []byte) error {
	in := targetFile{plainTarget: (*plainTarget)(t)}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return err
	}
	if in.Environment == nil {
		return nil
	}
	var environment *string
	if err := json.Unmarshal(in.Environment, &environment); err != nil {
		return err
	}
	if environment == nil {
		t.nullEnvironment = true
		return nil
	}
	t.Environment, t.emptyEnvironment = *environment, *environment == ""
	return nil
}

// scopeRe is the shape of a classic token scope, such as repo or read:packages. It keeps a scope
// from adding to the address it is put in.
var scopeRe = regexp.MustCompile(`^[a-z0-9_]+(:[a-z0-9_]+)?$`)

// newTokenPage is GitHub's page for a new classic personal access token.
const newTokenPage = "https://github.com/settings/tokens/new" //nolint:gosec // a page address, not a credential

// CreatePage is the web page where a person makes the value: the createUrl, or for a target
// with scopes the new token page with those scopes and the secret's name filled in. Empty when
// the configuration names neither.
func (k *Kind) CreatePage() string {
	if k.Target == nil || len(k.Target.Scopes) == 0 {
		return k.CreateURL
	}
	// A secret with a target has no placeholder, so Name is the name itself.
	return newTokenPage + "?scopes=" + strings.Join(k.Target.Scopes, ",") + "&description=" + url.QueryEscape(k.Name)
}

func (t *Target) validate() error {
	switch {
	case t.Type == TargetEnv:
		return t.validateEnv()
	case t.Type != TargetGitHub:
		return ferry.Errorf("target.type must be %q or %q; leave target out for Cloudflare Secrets Store", TargetGitHub, TargetEnv)
	case t.Variable != "":
		return ferry.Errorf("target.variable is only for the %s type", TargetEnv)
	case !validRepository(t.Repository):
		return ferry.Errorf("target.repository must be owner/name")
	case !slices.Contains(GitHubStores, t.Store):
		return ferry.Errorf("target.store must be one of %s", strings.Join(GitHubStores, ", "))
	case t.Store != StoreActions && (t.Environment != "" || t.emptyEnvironment):
		return ferry.Errorf("target.environment is only for the %s store", StoreActions)
	case t.emptyEnvironment || t.Store == StoreActions && t.nullEnvironment || t.Environment != "" && !validEnvironment(t.Environment):
		return ferry.Errorf("target.environment must name a GitHub Actions environment; leave it out for a repository secret")
	case t.Secret == "":
		return ferry.Errorf("target.secret, the secret's name on GitHub, is required")
	case strings.HasPrefix(strings.ToUpper(t.Secret), "GITHUB_"):
		return ferry.Errorf("target.secret must not start with GITHUB_, which GitHub keeps for itself")
	case !secretNameRe.MatchString(t.Secret):
		return ferry.Errorf("target.secret must be upper-case letters, digits and underscores, not starting with a digit")
	case t.Scopes != nil && len(t.Scopes) == 0:
		return ferry.Errorf("target.scopes is empty; name a scope, or leave it out")
	case slices.ContainsFunc(t.Scopes, func(s string) bool { return !scopeRe.MatchString(s) }):
		return ferry.Errorf("target.scopes must each be a classic token scope, such as repo or read:packages")
	}
	return nil
}

// variableRe is an environment variable's name. Lower case is allowed: Terraform reads TF_VAR_<name>.
var variableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (t *Target) validateEnv() error {
	switch {
	case t.Repository != "" || t.Store != "" || t.Secret != "" || t.Scopes != nil ||
		t.Environment != "" || t.emptyEnvironment || t.nullEnvironment:
		return ferry.Errorf("a target of type %s has only a variable", TargetEnv)
	case !variableRe.MatchString(t.Variable):
		return ferry.Errorf("target.variable must be letters, digits and underscores, not starting with a digit")
	}
	return nil
}

// checkDestinations refuses two entries, secrets or deploy keys, that set one GitHub secret.
func (c *Config) checkDestinations() error {
	seen := map[string]string{}
	for _, k := range c.DeployKeys {
		seen[destinationKey(k.Repository, StoreActions, k.Environment, k.Secret)] = "the deploy key " + k.Name
	}
	for _, k := range c.Kinds {
		t := k.Target
		if t == nil || t.Type != TargetGitHub {
			continue
		}
		key := destinationKey(t.Repository, t.Store, t.Environment, t.Secret)
		if other, ok := seen[key]; ok {
			return ferry.Errorf("secret %q and %s set the same GitHub secret, %s of %s", k.Kind, other, t.Secret, t.Repository)
		}
		seen[key] = "secret " + k.Kind
	}
	return nil
}

// UsesCloudflare reports whether the configuration has anything in Cloudflare Secrets Store:
// a secret with no target, or no secrets at all.
func (c *Config) UsesCloudflare() bool {
	return len(c.Kinds) == 0 || slices.ContainsFunc(c.Kinds, func(k *Kind) bool { return k.Target == nil })
}
