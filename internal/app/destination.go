package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/ferry"
	"github.com/tinkerbench-studio/secretferry/internal/target/cloudflare"
	"github.com/tinkerbench-studio/secretferry/internal/target/github"
)

// destination is where one secret is written, whichever target that is.
type destination interface {
	// exists reports whether the secret is set.
	exists(ctx context.Context) (bool, error)
	create(ctx context.Context, value string) error
	// replace overwrites a secret that exists has found.
	replace(ctx context.Context, value string) error
	// holder is who keeps the value and never shows it again.
	holder() string
	// place completes "set ...": where the secret is.
	place() string
	// describe names the destination in full, for before the value is read.
	describe() string
	// maxBytes is the largest value it takes.
	maxBytes() int
}

type cloudflareSecret struct {
	store    *cloudflare.Store
	name, id string
}

func (s *cloudflareSecret) exists(ctx context.Context) (bool, error) {
	id, found, err := s.store.Lookup(ctx, s.name)
	s.id = id
	return found, err
}

func (s *cloudflareSecret) create(ctx context.Context, value string) error {
	return s.store.Create(ctx, s.name, value)
}

func (s *cloudflareSecret) replace(ctx context.Context, value string) error {
	return s.store.Replace(ctx, s.id, value)
}

func (*cloudflareSecret) holder() string { return "Cloudflare" }
func (*cloudflareSecret) place() string  { return "in Secrets Store" }
func (*cloudflareSecret) maxBytes() int  { return cloudflare.MaxSecretBytes }

func (*cloudflareSecret) describe() string { return "Cloudflare Secrets Store" }

type githubSecret struct {
	store   *github.Store
	sealing github.SealingKey
	target  config.Target
}

func (s *githubSecret) exists(ctx context.Context) (bool, error) {
	return s.store.Has(ctx, s.target.Secret)
}

// create looks again first: GitHub's one call to write also overwrites, and the secret may have
// been set while the value was being read. That leaves only the moment between the two requests.
func (s *githubSecret) create(ctx context.Context, value string) error {
	if exists, err := s.exists(ctx); err != nil {
		return err
	} else if exists {
		return ferry.Errorf("Nothing was written: the secret was set %s while this command ran. To replace its value, use rotate.", s.place())
	}
	return s.replace(ctx, value)
}

func (s *githubSecret) replace(ctx context.Context, value string) error {
	return s.store.Set(ctx, s.target.Secret, value, s.sealing)
}

func (*githubSecret) holder() string { return "GitHub" }
func (*githubSecret) maxBytes() int  { return github.MaxSecretBytes }

// repositorySecret reports whether a target is an Actions secret of the repository itself.
func repositorySecret(t config.Target) bool {
	return t.Store == config.StoreActions && t.Environment == ""
}

func (s *githubSecret) place() string {
	if repositorySecret(s.target) {
		return fmt.Sprintf("as the Actions repository secret %s of %s", s.target.Secret, s.target.Repository)
	}
	if s.target.Store == config.StoreActions {
		return fmt.Sprintf("as the secret %s in the %s environment of %s", s.target.Secret, s.target.Environment, s.target.Repository)
	}
	return fmt.Sprintf("as the Dependabot secret %s of %s", s.target.Secret, s.target.Repository)
}

// describe quotes the environment if it has to: the configuration refuses ASCII control
// characters in it, but not every character a terminal acts on.
func (s *githubSecret) describe() string {
	environment := ""
	switch {
	case repositorySecret(s.target):
		environment = ", no environment (a repository secret)"
	case s.target.Store == config.StoreActions:
		environment = ", environment " + printable(s.target.Environment)
	}
	return fmt.Sprintf("GitHub repository %s, store %s%s, secret %s", s.target.Repository, s.target.Store, environment, s.target.Secret)
}

// targets connects to each service once, when a secret first needs it, so that a
// configuration only needs the settings and tokens of the targets it uses.
type targets struct {
	env        Env
	cfg        *config.Config
	cloudflare *cloudflare.Store
	token      string
}

// open finds the secret's destination. It changes nothing, and for GitHub reads the store's
// public key, so a token that cannot use the store is refused before anything else happens.
func (t *targets) open(ctx context.Context, name string) (destination, error) {
	kind, _, _ := t.cfg.Match(name)
	if kind.Target == nil {
		store, err := t.cloudflareStore(ctx)
		if err != nil {
			return nil, err
		}
		return &cloudflareSecret{store: store, name: name}, nil
	}
	if kind.Target.Type == config.TargetEnv {
		return nil, ferry.Errorf("%s is written nowhere: `secretferry run` gives it to a command from its 1Password item. To change its value, edit that item.", name)
	}
	store, err := t.githubStore(*kind.Target)
	if err != nil {
		return nil, err
	}
	sealing, err := store.SealingKey(ctx)
	if err != nil {
		return nil, err
	}
	return &githubSecret{store: store, sealing: sealing, target: *kind.Target}, nil
}

func (t *targets) cloudflareStore(ctx context.Context) (*cloudflare.Store, error) {
	if t.cloudflare == nil {
		store, err := connect(ctx, t.env, t.cfg)
		if err != nil {
			return nil, err
		}
		t.cloudflare = store
	}
	return t.cloudflare, nil
}

func (t *targets) githubStore(target config.Target) (*github.Store, error) {
	permission := github.DependabotPermission
	switch {
	case repositorySecret(target):
		permission = github.RepositoryPermission
	case target.Store == config.StoreActions:
		permission = github.ActionsPermission
	}
	if t.token == "" {
		token, err := githubToken(t.env)
		if err != nil {
			return nil, ferry.Errorf("%v The token needs access to %s: %s.", err, target.Repository, permission)
		}
		t.token = token
	}
	repo := githubRepo(t.env, t.token, target.Repository)
	switch target.Store {
	case config.StoreActions:
		if repositorySecret(target) {
			return repo.RepositoryStore(), nil
		}
		return repo.ActionsStore(target.Environment), nil
	case config.StoreDependabot:
		return repo.DependabotStore(), nil
	}
	return nil, ferry.Errorf("There is no GitHub store of that kind.")
}

// githubListing is one GitHub store the configuration writes to, and the secrets it declares there.
type githubListing struct {
	target   config.Target
	declared map[string]bool
}

func (l githubListing) title() string {
	if repositorySecret(l.target) {
		return "Actions repository secrets of " + l.target.Repository
	}
	if l.target.Store == config.StoreActions {
		return fmt.Sprintf("secrets of the %s environment of %s", l.target.Environment, l.target.Repository)
	}
	return "Dependabot secrets of " + l.target.Repository
}

// githubListings is each GitHub store that a secret's target names, once, in the order of the
// file. A deploy key's environment secret counts as declared in its store.
func githubListings(cfg *config.Config) []githubListing {
	var listings []githubListing
	same := func(a config.Target, repository, store, environment string) bool {
		return strings.EqualFold(a.Repository, repository) && a.Store == store && strings.EqualFold(a.Environment, environment)
	}
	for _, k := range cfg.Kinds {
		if k.Target == nil || k.Target.Type != config.TargetGitHub {
			continue
		}
		i := slices.IndexFunc(listings, func(l githubListing) bool {
			return same(l.target, k.Target.Repository, k.Target.Store, k.Target.Environment)
		})
		if i < 0 {
			i = len(listings)
			listings = append(listings, githubListing{target: *k.Target, declared: map[string]bool{}})
		}
		listings[i].declared[k.Target.Secret] = true
	}
	for _, key := range cfg.DeployKeys {
		for _, l := range listings {
			if same(l.target, key.Repository, config.StoreActions, key.Environment) {
				l.declared[key.Secret] = true
			}
		}
	}
	return listings
}

func (t *targets) githubNames(ctx context.Context, listing githubListing) ([]string, error) {
	store, err := t.githubStore(listing.target)
	if err != nil {
		return nil, err
	}
	return store.Names(ctx)
}
