package config

import (
	"regexp"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// DeployKey is an SSH key that deploy-key makes: its public half becomes a deploy key on a
// repository, its private half a GitHub Actions environment secret there.
type DeployKey struct {
	// Name is the short name the --key flag takes.
	Name string `json:"name"`
	// Repository is "owner/name".
	Repository string `json:"repository"`
	// Environment is the GitHub Actions environment that holds the secret.
	Environment string `json:"environment"`
	// Secret is the name of the environment secret that gets the private key.
	Secret string `json:"secret"`
	// Title names the deploy key on GitHub, and is how an older one is recognised when it
	// is replaced. Default: DefaultTitle.
	Title string `json:"title"`
	// Write lets the key push. Without it the key can only read.
	Write bool `json:"write"`
	// OnePasswordItem is the title of this key's SSH Key item in onePassword.vault, in place
	// of the one onePassword.itemTitle gives. A key that names its item always uses it.
	OnePasswordItem string `json:"onePasswordItem"`
}

// DefaultTitle is the deploy key's title when the configuration gives none. It says where
// the private half is, so no other destination's key has it.
func DefaultTitle(environment, secret string) string {
	return "secretferry: " + environment + "/" + secret
}

var (
	repositoryRe = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	// GitHub stores secret names in upper case, and keeps GITHUB_ for itself.
	secretNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
}

func validRepository(s string) bool {
	return repositoryRe.MatchString(s) && !strings.HasSuffix(s, "/.") && !strings.HasSuffix(s, "/..")
}

func validEnvironment(s string) bool {
	return s != "" && s != "." && s != ".." && !hasControl(s)
}

// destinationKey is the same for two configurations of one GitHub secret.
func destinationKey(repository, store, environment, secret string) string {
	return strings.ToLower(repository) + "\n" + store + "\n" + strings.ToLower(environment) + "\n" + secret
}

func (c *Config) validateDeployKeys() error {
	if len(c.DeployKeys) == 0 {
		return nil
	}
	// A copy, so filling in a default title leaves Raw as the file was written.
	keys := append([]DeployKey(nil), c.DeployKeys...)
	names, titles, secrets := map[string]bool{}, map[string]bool{}, map[string]bool{}
	items := map[string]bool{}
	for i := range keys {
		k := &keys[i]
		if !kindRe.MatchString(k.Name) {
			return ferry.Errorf("deployKeys[%d].name must be lower-case letters, digits and hyphens", i)
		}
		if names[k.Name] {
			return ferry.Errorf("the deploy key %q is declared twice", k.Name)
		}
		names[k.Name] = true
		if !validRepository(k.Repository) {
			return ferry.Errorf("deploy key %q: repository must be owner/name", k.Name)
		}
		if !validEnvironment(k.Environment) {
			return ferry.Errorf("deploy key %q: environment must name a GitHub Actions environment", k.Name)
		}
		if !secretNameRe.MatchString(k.Secret) || strings.HasPrefix(k.Secret, "GITHUB_") {
			return ferry.Errorf("deploy key %q: secret must be upper-case letters, digits and underscores, not starting with a digit or GITHUB_", k.Name)
		}
		if k.Title == "" {
			k.Title = DefaultTitle(k.Environment, k.Secret)
		}
		if hasControl(k.Title) {
			return ferry.Errorf("deploy key %q: title must be one line", k.Name)
		}
		if k.OnePasswordItem != "" {
			if c.OnePassword.Vault == "" {
				return ferry.Errorf("deploy key %q: onePasswordItem needs onePassword.vault", k.Name)
			}
			// op would read a leading hyphen as an option.
			if hasControl(k.OnePasswordItem) || strings.HasPrefix(k.OnePasswordItem, "-") {
				return ferry.Errorf("deploy key %q: onePasswordItem must be one line that does not start with a hyphen", k.Name)
			}
			// GitHub refuses one public key as two deploy keys.
			if items[k.OnePasswordItem] {
				return ferry.Errorf("two deploy keys use the 1Password item %q; give each its own", k.OnePasswordItem)
			}
			items[k.OnePasswordItem] = true
		}
		// Replacing one deploy key must never delete another's, or overwrite its secret.
		repository := strings.ToLower(k.Repository)
		title := repository + "\n" + k.Title
		if titles[title] {
			return ferry.Errorf("two deploy keys for %s have the title %q; give each its own", k.Repository, k.Title)
		}
		titles[title] = true
		secret := destinationKey(k.Repository, StoreActions, k.Environment, k.Secret)
		if secrets[secret] {
			return ferry.Errorf("two deploy keys set the secret %s in the %s environment of %s", k.Secret, k.Environment, k.Repository)
		}
		secrets[secret] = true
	}
	c.DeployKeys = keys
	return nil
}

// DeployKeyItemTitle is the title of the deploy key's 1Password item: the one it names, else
// the onePassword.itemTitle template with owner/repository/name for {name}, so that keys of
// different repositories in one vault do not share an item.
func (c *Config) DeployKeyItemTitle(k DeployKey) string {
	if k.OnePasswordItem != "" {
		return k.OnePasswordItem
	}
	return c.ItemTitle(k.Repository + "/" + k.Name)
}

// DeployKey returns the deploy key declared under this short name.
func (c *Config) DeployKey(name string) (DeployKey, bool) {
	for _, k := range c.DeployKeys {
		if k.Name == name {
			return k, true
		}
	}
	return DeployKey{}, false
}

// DeployKeyNames lists the declared deploy keys, in the order of the file.
func (c *Config) DeployKeyNames() []string {
	names := make([]string, 0, len(c.DeployKeys))
	for _, k := range c.DeployKeys {
		names = append(names, k.Name)
	}
	return names
}
