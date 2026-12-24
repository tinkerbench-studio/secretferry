package config

import (
	"slices"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// TargetGitHub is the one target type a secret can name. A secret with no target goes to
// Cloudflare Secrets Store.
const TargetGitHub = "github"

// The places on GitHub a secret can go.
const (
	// StoreActions is an Actions environment's secrets.
	StoreActions = "actions"
	// StoreDependabot is the repository's Dependabot secrets.
	StoreDependabot = "dependabot"
)

// GitHubStores lists every GitHub store, for messages.
var GitHubStores = []string{StoreActions, StoreDependabot}

// Target is where a secret is written when that is not Cloudflare.
type Target struct {
	// Type is TargetGitHub.
	Type string `json:"type"`
	// Repository is "owner/name".
	Repository string `json:"repository"`
	// Store is one of GitHubStores.
	Store string `json:"store"`
	// Environment is the Actions environment, for StoreActions only.
	Environment string `json:"environment"`
	// Secret is the name the secret has on GitHub.
	Secret string `json:"secret"`
}

func (t *Target) validate() error {
	switch {
	case t.Type != TargetGitHub:
		return ferry.Errorf("target.type must be %q; leave target out for Cloudflare Secrets Store", TargetGitHub)
	case !validRepository(t.Repository):
		return ferry.Errorf("target.repository must be owner/name")
	case !slices.Contains(GitHubStores, t.Store):
		return ferry.Errorf("target.store must be one of %s", strings.Join(GitHubStores, ", "))
	case t.Store == StoreActions && !validEnvironment(t.Environment):
		return ferry.Errorf("target.environment must name a GitHub Actions environment")
	case t.Store != StoreActions && t.Environment != "":
		return ferry.Errorf("target.environment is only for the %s store", StoreActions)
	case t.Secret == "":
		return ferry.Errorf("target.secret, the secret's name on GitHub, is required")
	case strings.HasPrefix(strings.ToUpper(t.Secret), "GITHUB_"):
		return ferry.Errorf("target.secret must not start with GITHUB_, which GitHub keeps for itself")
	case !secretNameRe.MatchString(t.Secret):
		return ferry.Errorf("target.secret must be upper-case letters, digits and underscores, not starting with a digit")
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
		if t == nil {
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
