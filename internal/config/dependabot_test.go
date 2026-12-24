package config

import (
	"strings"
	"testing"
)

func dependabotConfig(entries ...string) []byte {
	return []byte(`{"onePassword":{"vault":"Acme"},"dependabotSecrets":[` + strings.Join(entries, ",") + `]}`)
}

const goodEntry = `{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN","scopes":["read:packages"]}`

func TestADependabotSecretIsAccepted(t *testing.T) {
	cfg, err := Parse(dependabotConfig(goodEntry,
		`{"name":"admin","repository":"acme/gadgets","secret":"PACKAGES_TOKEN","onePasswordItem":"shared","scopes":["repo","admin:ssh_signing_key"]}`), "secretferry.json")
	if err != nil {
		t.Fatal(err)
	}
	first, _ := cfg.DependabotSecret("packages")
	second, _ := cfg.DependabotSecret("admin")
	if got := cfg.DependabotItemTitle(first); got != "secretferry - acme/widgets/dependabot/packages" {
		t.Errorf("title %q", got)
	}
	if got := cfg.DependabotItemTitle(second); got != "shared" {
		t.Errorf("title %q", got)
	}
}

func TestDependabotSecretsThatAreRefused(t *testing.T) {
	// Each differs from the good entry in one thing only.
	entry := func(old, new string) []byte { return dependabotConfig(strings.Replace(goodEntry, old, new, 1)) }
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"no name":                {entry(`"name":"packages",`, ""), "name must be"},
		"a name with a space":    {entry(`"packages"`, `"pack ages"`), "name must be"},
		"no repository":          {entry(`"repository":"acme/widgets",`, ""), "repository must be owner/name"},
		"a repository alone":     {entry("acme/widgets", "widgets"), "repository must be owner/name"},
		"a repository path":      {entry("acme/widgets", "acme/.."), "repository must be owner/name"},
		"no secret":              {entry(`"secret":"PACKAGES_TOKEN",`, ""), "secret must be"},
		"a lower-case secret":    {entry("PACKAGES_TOKEN", "packages_token"), "secret must be"},
		"a secret with a digit":  {entry("PACKAGES_TOKEN", "1TOKEN"), "secret must be"},
		"a GITHUB_ secret":       {entry("PACKAGES_TOKEN", "GITHUB_TOKEN"), "GITHUB_"},
		"an empty scope":         {entry("read:packages", ""), "classic token scope"},
		"a scope with &":         {entry("read:packages", "repo&x=1"), "classic token scope"},
		"two scopes in one":      {entry("read:packages", "repo,workflow"), "classic token scope"},
		"a hyphenated item":      {entry(`"scopes"`, `"onePasswordItem":"--vault","scopes"`), "hyphen"},
		"an item without vault":  {[]byte(`{"dependabotSecrets":[{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN","onePasswordItem":"x"}]}`), "needs onePassword.vault"},
		"two of one name":        {dependabotConfig(goodEntry, strings.Replace(goodEntry, "PACKAGES_TOKEN", "OTHER", 1)), "declared twice"},
		"two for the one secret": {dependabotConfig(goodEntry, strings.NewReplacer(`"packages"`, `"again"`, "acme/widgets", "Acme/Widgets").Replace(goodEntry)), "set the secret PACKAGES_TOKEN"},
	} {
		_, err := Parse(c.data, "secretferry.json")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
