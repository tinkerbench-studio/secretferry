package testfake

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/nacl/box"
)

// GitHubKey is a deploy key the fake holds.
type GitHubKey struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Key      string `json:"key"`
	ReadOnly bool   `json:"read_only"`
}

// GitHub is an in-memory repository with Actions secrets of its own, one Actions environment and
// Dependabot secrets, each with its own public key. Unlike the real API it keeps what a secret decrypts to, so a test
// can check what was sent.
type GitHub struct {
	Server      *httptest.Server
	Repository  string
	Environment string
	Token       string

	mu             sync.Mutex
	environmentKey sealingPair
	dependabotKey  sealingPair
	repositoryKey  sealingPair
	nextID         int64

	Keys []GitHubKey
	// Secrets is the environment's secrets, Actions the repository's own Actions secrets, Dependabot the repository's Dependabot secrets.
	Secrets    map[string]string
	Actions    map[string]string
	Dependabot map[string]string
	// Log is each request that changes something, as "METHOD path", in order.
	Log []string
	// Bodies is every request body as it arrived.
	Bodies []string
	// Fail answers 500, or FailStatus, to a request whose "METHOD path" starts with it.
	Fail       string
	FailStatus int
	// FailMessage is what that answer says, in place of "Server Error".
	FailMessage string
}

type sealingPair struct {
	id      string
	public  *[32]byte
	private *[32]byte
}

func newSealingPair(id string) sealingPair {
	public, private, err := box.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return sealingPair{id: id, public: public, private: private}
}

// NewGitHub starts the fake.
func NewGitHub(repository, environment, token string) *GitHub {
	g := &GitHub{Repository: repository, Environment: environment, Token: token, nextID: 1,
		environmentKey: newSealingPair("k1"), dependabotKey: newSealingPair("k2"), repositoryKey: newSealingPair("k3"),
		Secrets: map[string]string{}, Actions: map[string]string{}, Dependabot: map[string]string{}}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	return g
}

// AddPublicKey puts a deploy key with this public key there before the test begins.
func (g *GitHub) AddPublicKey(title, key string, readOnly bool) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.add(GitHubKey{Title: title, Key: key, ReadOnly: readOnly})
}

// AddKey puts a deploy key there before the test begins.
func (g *GitHub) AddKey(title string) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.add(GitHubKey{Title: title, Key: "ssh-ed25519 AAAA-old-" + strconv.FormatInt(g.nextID, 10)})
}

func (g *GitHub) add(k GitHubKey) int64 {
	k.ID = g.nextID
	g.nextID++
	g.Keys = append(g.Keys, k)
	return k.ID
}

func answer(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, message string) {
	answer(w, status, map[string]string{"message": message})
}

func (g *GitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	g.Bodies = append(g.Bodies, string(raw))
	if r.Header.Get("Authorization") != "Bearer "+g.Token {
		refuse(w, 401, "Bad credentials")
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/repos/"+g.Repository)
	if !ok {
		refuse(w, 404, "Not Found")
		return
	}
	line := r.Method + " " + path
	if r.Method != http.MethodGet {
		g.Log = append(g.Log, line)
	}
	if g.Fail != "" && strings.HasPrefix(line, g.Fail) {
		status, message := 500, "Server Error"
		if g.FailStatus != 0 {
			status = g.FailStatus
		}
		if g.FailMessage != "" {
			message = g.FailMessage
		}
		refuse(w, status, message)
		return
	}

	secrets, store, key := "/environments/"+g.Environment+"/secrets/", g.Secrets, g.environmentKey
	// The repository's Actions secrets and Dependabot's work like an environment's, under their own path and key.
	if strings.HasPrefix(path, "/actions/secrets") {
		secrets, store, key = "/actions/secrets/", g.Actions, g.repositoryKey //nolint:gosec // a path, a map and a test key pair
	}
	if strings.HasPrefix(path, "/dependabot/secrets") {
		secrets, store, key = "/dependabot/secrets/", g.Dependabot, g.dependabotKey //nolint:gosec // a path, a map and a test key pair
	}
	switch {
	case line == "GET "+secrets+"public-key":
		answer(w, 200, map[string]string{"key_id": key.id, "key": base64.StdEncoding.EncodeToString(key.public[:])})
	case line == "GET "+strings.TrimSuffix(secrets, "/"):
		names := slices.Sorted(maps.Keys(store))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		from := min((page-1)*size, len(names))
		listed := []map[string]string{}
		for _, name := range names[from:min(from+size, len(names))] {
			listed = append(listed, map[string]string{"name": name})
		}
		answer(w, 200, map[string]any{"total_count": len(names), "secrets": listed})
	case strings.HasPrefix(path, secrets) && r.Method == http.MethodGet:
		name := strings.TrimPrefix(path, secrets)
		if _, ok := store[name]; !ok {
			refuse(w, 404, "Not Found")
			return
		}
		answer(w, 200, map[string]string{"name": name})
	case strings.HasPrefix(path, secrets) && r.Method == http.MethodPut:
		var body struct {
			Encrypted string `json:"encrypted_value"`
			KeyID     string `json:"key_id"`
		}
		_ = json.Unmarshal(raw, &body)
		sealed, err := base64.StdEncoding.DecodeString(body.Encrypted)
		value, opened := box.OpenAnonymous(nil, sealed, key.public, key.private)
		if err != nil || !opened || body.KeyID != key.id {
			refuse(w, 422, "Bad encryption")
			return
		}
		store[strings.TrimPrefix(path, secrets)] = string(value)
		w.WriteHeader(201)
	case line == "GET /keys":
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		from := min((page-1)*size, len(g.Keys))
		answer(w, 200, append([]GitHubKey{}, g.Keys[from:min(from+size, len(g.Keys))]...))
	case line == "POST /keys":
		var k GitHubKey
		_ = json.Unmarshal(raw, &k)
		for _, there := range g.Keys {
			if there.Key == k.Key {
				refuse(w, 422, "key is already in use")
				return
			}
		}
		g.add(k)
		answer(w, 201, k)
	case strings.HasPrefix(path, "/keys/") && r.Method == http.MethodDelete:
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/keys/"), 10, 64)
		for i, k := range g.Keys {
			if k.ID == id {
				g.Keys = append(g.Keys[:i], g.Keys[i+1:]...)
				w.WriteHeader(204)
				return
			}
		}
		refuse(w, 404, "Not Found")
	default:
		refuse(w, 404, "Not Found")
	}
}
