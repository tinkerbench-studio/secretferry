package config

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

// A valid configuration for each store; each refusal below changes one thing.
func targetEntry(change map[string]any, store string) map[string]any {
	target := map[string]any{"type": "github", "repository": "acme/widgets", "store": store, "secret": "PACKAGES_TOKEN"}
	if store == "actions" {
		target["environment"] = "release"
	}
	maps.Copy(target, change)
	for k, v := range target {
		if v == nil {
			delete(target, k)
		}
	}
	return map[string]any{"kind": "token", "name": "acme-token", "target": target}
}

func parse(t *testing.T, file map[string]any) error {
	t.Helper()
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Parse(raw, "secretferry.json")
	return err
}

func TestAGitHubTargetIsValid(t *testing.T) {
	for _, store := range GitHubStores {
		if err := parse(t, map[string]any{"secrets": []any{targetEntry(nil, store)}}); err != nil {
			t.Errorf("%s: %v", store, err)
		}
	}
}

func TestATargetIsRefused(t *testing.T) {
	const (
		kind       = "target.type must be"
		repository = "target.repository must be owner/name"
		secretName = "target.secret must be upper-case"
		prefix     = "must not start with GITHUB_"
		environ    = "target.environment must name"
	)
	cases := map[string]struct {
		store  string
		change map[string]any
		want   string
	}{
		"unknown target":                {"dependabot", map[string]any{"type": "gitlab"}, kind},
		"no target type":                {"dependabot", map[string]any{"type": nil}, kind},
		"unknown store":                 {"dependabot", map[string]any{"store": "codespaces"}, "target.store must be one of actions, dependabot"},
		"no store":                      {"dependabot", map[string]any{"store": nil}, "target.store must be one of"},
		"no repository":                 {"dependabot", map[string]any{"repository": nil}, repository},
		"a repository with no owner":    {"dependabot", map[string]any{"repository": "widgets"}, repository},
		"a repository of dots":          {"dependabot", map[string]any{"repository": "acme/.."}, repository},
		"no secret name":                {"dependabot", map[string]any{"secret": nil}, "target.secret, the secret's name on GitHub, is required"},
		"a lower-case secret name":      {"dependabot", map[string]any{"secret": "packages_token"}, secretName},
		"a secret name with a slash":    {"dependabot", map[string]any{"secret": "A/B"}, secretName},
		"a GITHUB_ name":                {"dependabot", map[string]any{"secret": "GITHUB_TOKEN"}, prefix},
		"a github_ name":                {"actions", map[string]any{"secret": "github_token"}, prefix},
		"an environment written empty":  {"actions", map[string]any{"environment": ""}, "leave it out for a repository secret"},
		"an environment written null":   {"actions", map[string]any{"environment": json.RawMessage("null")}, "leave it out for a repository secret"},
		"an empty one for dependabot":   {"dependabot", map[string]any{"environment": ""}, "target.environment is only for the actions store"},
		"an environment of dots":        {"actions", map[string]any{"environment": ".."}, environ},
		"an environment for dependabot": {"dependabot", map[string]any{"environment": "release"}, "target.environment is only for the actions store"},
		"an unknown field":              {"dependabot", map[string]any{"organisation": "acme"}, "unknown field"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := parse(t, map[string]any{"secrets": []any{targetEntry(tc.change, tc.store)}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestATargetsNameHasNoPlaceholder(t *testing.T) {
	entry := targetEntry(nil, "dependabot")
	entry["name"], entry["params"] = "acme-{env}-token", map[string]any{"env": "[a-z]+"}
	if err := parse(t, map[string]any{"secrets": []any{entry}}); err == nil || !strings.Contains(err.Error(), "has no {placeholder}") {
		t.Errorf("got %v", err)
	}
}

func TestTwoEntriesSettingOneGitHubSecretAreRefused(t *testing.T) {
	second := func(change map[string]any, store string) map[string]any {
		entry := targetEntry(change, store)
		entry["kind"], entry["name"] = "other", "acme-other"
		return entry
	}
	for _, store := range GitHubStores {
		change := map[string]any{"repository": "Acme/Widgets"}
		if store == "actions" {
			change["environment"] = "Release"
		}
		err := parse(t, map[string]any{"secrets": []any{targetEntry(nil, store), second(change, store)}})
		if err == nil || !strings.Contains(err.Error(), "set the same GitHub secret") {
			t.Errorf("%s: got %v", store, err)
		}
	}
	key := map[string]any{"name": "release", "repository": "acme/widgets", "environment": "release", "secret": "PACKAGES_TOKEN"}
	err := parse(t, map[string]any{"secrets": []any{targetEntry(nil, "actions")}, "deployKeys": []any{key}})
	if err == nil || !strings.Contains(err.Error(), "the deploy key release set the same GitHub secret") {
		t.Errorf("a deploy key: got %v", err)
	}
	// The same name elsewhere is another secret.
	for label, other := range map[string]map[string]any{
		"store":      second(nil, "actions"),
		"repository": second(map[string]any{"repository": "acme/gadgets"}, "dependabot"),
	} {
		if err := parse(t, map[string]any{"secrets": []any{targetEntry(nil, "dependabot"), other}}); err != nil {
			t.Errorf("another %s: %v", label, err)
		}
	}
}

// The actions store with no environment is the repository's own secrets.
func TestARepositorySecretTarget(t *testing.T) {
	repository := targetEntry(map[string]any{"environment": nil}, "actions")
	if err := parse(t, map[string]any{"secrets": []any{repository}}); err != nil {
		t.Fatal(err)
	}
	again := targetEntry(map[string]any{"environment": nil, "repository": "Acme/Widgets"}, "actions")
	again["kind"], again["name"] = "other", "acme-other"
	err := parse(t, map[string]any{"secrets": []any{repository, again}})
	if err == nil || !strings.Contains(err.Error(), "set the same GitHub secret") {
		t.Errorf("twice: got %v", err)
	}
	// An environment's secret, a Dependabot secret and a deploy key's of the same name are others.
	for label, store := range map[string]string{"environment": "actions", "dependabot": "dependabot"} {
		other := targetEntry(nil, store)
		other["kind"], other["name"] = "other", "acme-other"
		if err := parse(t, map[string]any{"secrets": []any{repository, other}}); err != nil {
			t.Errorf("%s: %v", label, err)
		}
	}
	key := map[string]any{"name": "release", "repository": "acme/widgets", "environment": "release", "secret": "PACKAGES_TOKEN"}
	if err := parse(t, map[string]any{"secrets": []any{repository}, "deployKeys": []any{key}}); err != nil {
		t.Errorf("a deploy key: %v", err)
	}
}
