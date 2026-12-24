package config

import (
	"regexp"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// DependabotSecret is a repository's Dependabot secret that dependabot-secret sets from a value
// someone else made, such as a token. The value is never generated.
type DependabotSecret struct {
	// Name is the short name the --key flag takes.
	Name string `json:"name"`
	// Repository is "owner/name".
	Repository string `json:"repository"`
	// Secret is the name of the Dependabot secret.
	Secret string `json:"secret"`
	// OnePasswordItem is the title of the value's item in onePassword.vault, in place of the
	// one onePassword.itemTitle gives.
	OnePasswordItem string `json:"onePasswordItem"`
	// Scopes are the classic-token scopes, such as read:packages, when the value is a GitHub
	// classic token: the command then shows the page that makes one.
	Scopes []string `json:"scopes"`
}

// A classic token's scope, such as repo, read:packages or admin:ssh_signing_key.
var scopeRe = regexp.MustCompile(`^[a-z_]+(:[a-z_]+)?$`)

func (c *Config) validateDependabotSecrets() error {
	names, secrets := map[string]bool{}, map[string]bool{}
	for i, s := range c.DependabotSecrets {
		if !kindRe.MatchString(s.Name) {
			return ferry.Errorf("dependabotSecrets[%d].name must be lower-case letters, digits and hyphens", i)
		}
		if names[s.Name] {
			return ferry.Errorf("the Dependabot secret %q is declared twice", s.Name)
		}
		names[s.Name] = true
		if !validRepository(s.Repository) {
			return ferry.Errorf("Dependabot secret %q: repository must be owner/name", s.Name)
		}
		if !validSecretName(s.Secret) {
			return ferry.Errorf("Dependabot secret %q: secret must be upper-case letters, digits and underscores, not starting with a digit or GITHUB_", s.Name)
		}
		for _, scope := range s.Scopes {
			if !scopeRe.MatchString(scope) {
				return ferry.Errorf("Dependabot secret %q: each of scopes must be a classic token scope, such as read:packages", s.Name)
			}
		}
		if s.OnePasswordItem != "" {
			if c.OnePassword.Vault == "" {
				return ferry.Errorf("Dependabot secret %q: onePasswordItem needs onePassword.vault", s.Name)
			}
			// op would read a leading hyphen as an option.
			if hasControl(s.OnePasswordItem) || strings.HasPrefix(s.OnePasswordItem, "-") {
				return ferry.Errorf("Dependabot secret %q: onePasswordItem must be one line that does not start with a hyphen", s.Name)
			}
		}
		target := strings.ToLower(s.Repository) + "\n" + s.Secret
		if secrets[target] {
			return ferry.Errorf("two dependabotSecrets set the secret %s of %s", s.Secret, s.Repository)
		}
		secrets[target] = true
	}
	return nil
}

// DependabotItemTitle is the title of the value's 1Password item: the one the entry names, else
// the onePassword.itemTitle template with owner/repository/dependabot/name for {name}, which no
// deploy key's item has.
func (c *Config) DependabotItemTitle(s DependabotSecret) string {
	if s.OnePasswordItem != "" {
		return s.OnePasswordItem
	}
	return c.ItemTitle(s.Repository + "/dependabot/" + s.Name)
}

// DependabotSecret returns the entry declared under this short name.
func (c *Config) DependabotSecret(name string) (DependabotSecret, bool) {
	for _, s := range c.DependabotSecrets {
		if s.Name == name {
			return s, true
		}
	}
	return DependabotSecret{}, false
}

// DependabotSecretNames lists the declared Dependabot secrets, in the order of the file.
func (c *Config) DependabotSecretNames() []string {
	names := make([]string, 0, len(c.DependabotSecrets))
	for _, s := range c.DependabotSecrets {
		names = append(names, s.Name)
	}
	return names
}
