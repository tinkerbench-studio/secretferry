package github

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// MaxSecretBytes is the largest value GitHub takes for a secret.
const MaxSecretBytes = 48 * 1024

// What a token needs for each store. Reading is enough to list.
const (
	ActionsPermission    = "the repo scope, or for a fine-grained token the repository permission Environments, read and write (read is enough for list and check)"
	RepositoryPermission = "the repo scope, or for a fine-grained token the repository permission Secrets, read and write (read is enough for list and check)"
	DependabotPermission = "the repo scope, or for a fine-grained token the repository permission Dependabot secrets, read and write (read is enough for list and check)"
)

func needs(repository, permission string) string {
	return "The token needs access to " + repository + ": " + permission + "."
}

// Store is one of the places GitHub keeps a repository's secrets. They differ only in their
// address and the permission they take, so another one is another constructor.
type Store struct {
	repo Repo
	path string
	// environment is set for an environment's secrets.
	environment string
	// whose names the store's key in a message.
	whose string
}

// RepositoryStore is the repository's own Actions secrets.
func (r *Repo) RepositoryStore() *Store {
	s := &Store{repo: *r, path: "/actions/secrets", whose: "the repository's Actions secrets"}
	s.repo.permission = RepositoryPermission
	return s
}

// ActionsStore is the secrets of one Actions environment of the repository.
func (r *Repo) ActionsStore(environment string) *Store {
	s := &Store{repo: *r, path: environmentPath(environment), environment: environment, whose: fmt.Sprintf("the environment %q", environment)}
	s.repo.permission = ActionsPermission
	return s
}

// DependabotStore is the repository's Dependabot secrets.
func (r *Repo) DependabotStore() *Store {
	s := &Store{repo: *r, path: "/dependabot/secrets", whose: "Dependabot"}
	s.repo.permission = DependabotPermission
	return s
}

// SealingKey reads the store's public key. It changes nothing.
func (s *Store) SealingKey(ctx context.Context) (SealingKey, error) {
	status, sealing, err := s.repo.publicKey(ctx, s.path, s.whose)
	if status == http.StatusNotFound && s.environment != "" {
		return SealingKey{}, ferry.Errorf("%v %s", s.repo.noEnvironment(s.environment), needs(s.repo.Name, s.repo.permission))
	}
	return sealing, err
}

// Has reports whether the store has a secret of this name. GitHub never shows its value.
func (s *Store) Has(ctx context.Context, name string) (bool, error) {
	return s.repo.hasSecret(ctx, s.path, name)
}

// Set creates or replaces a secret with the value as it is, encrypted to the store's key. The
// value is removed from anything the API says back.
func (s *Store) Set(ctx context.Context, name, value string, sealing SealingKey) error {
	repo := s.repo
	repo.hide = value
	return repo.putSecret(ctx, s.path, name, value, sealing)
}

// Names lists every secret's name in the store, sorted.
func (s *Store) Names(ctx context.Context) ([]string, error) {
	var names []string
	for page := 1; ; page++ {
		var out struct {
			Secrets []struct {
				Name string `json:"name"`
			} `json:"secrets"`
		}
		query := "?per_page=" + strconv.Itoa(perPage) + "&page=" + strconv.Itoa(page)
		if _, err := s.repo.call(ctx, http.MethodGet, s.path+query, nil, &out); err != nil {
			return nil, err
		}
		for _, secret := range out.Secrets {
			names = append(names, secret.Name)
		}
		if len(out.Secrets) < perPage {
			sort.Strings(names)
			return names, nil
		}
	}
}
