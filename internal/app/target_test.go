package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tinkerbench-studio/secretferry/internal/target/github"
	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

const (
	depName   = "acme-packages-token"
	envName   = "acme-release-token"
	depSecret = "PACKAGES_TOKEN"
	envSecret = "RELEASE_TOKEN"
	ghValue   = `ghp_"SECRET"\value-123`
	ghToken   = "gh-token"
)

const depEntry = `{"kind": "packages-token", "name": "acme-packages-token", "generate": "base64-32",
  "target": {"type": "github", "repository": "acme/widgets", "store": "dependabot", "secret": "PACKAGES_TOKEN"}}`

const envEntry = `{"kind": "release-token", "name": "acme-release-token", "generate": "base64-32",
  "target": {"type": "github", "repository": "acme/widgets", "store": "actions", "environment": "release", "secret": "RELEASE_TOKEN"}}`

// githubOnly has no cloudflare settings at all.
const githubOnly = `{"onePassword": {"vault": "Acme"}, "secrets": [` + depEntry + `,` + envEntry + `]}`

func targetHarness(t *testing.T, configuration string) (*harness, *testfake.GitHub) {
	t.Helper()
	h := newHarness(t, testfake.Options{})
	g := testfake.NewGitHub("acme/widgets", "release", ghToken)
	t.Cleanup(g.Server.Close)
	h.env.GitHubURL = g.Server.URL
	h.envVars = map[string]string{"GH_TOKEN": ghToken}
	h.config = filepath.Join(t.TempDir(), "secretferry.json")
	if err := os.WriteFile(h.config, []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, g
}

func (h *harness) with(args ...string) int {
	h.t.Helper()
	return h.run(append(args, "--config", h.config)...)
}

// ok fails unless the command succeeds.
func (h *harness) ok(args ...string) string {
	h.t.Helper()
	if code := h.with(args...); code != 0 {
		h.t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, h.stdout.String(), h.stderr.String())
	}
	return h.stdout.String()
}

// refused fails unless the command fails with a message holding each of want.
func (h *harness) refused(want []string, args ...string) {
	h.t.Helper()
	if code := h.with(args...); code != 1 {
		h.t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, h.stdout.String(), h.stderr.String())
	}
	for _, text := range want {
		if !strings.Contains(h.stderr.String(), text) {
			h.t.Errorf("%v: stderr %q does not say %q", args, h.stderr.String(), text)
		}
	}
}

// assertNotSent fails if the value was shown, was an argument or reached GitHub unencrypted.
func assertNotSent(h *harness, g *testfake.GitHub, value string) {
	h.t.Helper()
	h.assertNeverShown(value)
	quoted, err := json.Marshal(value)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, text := range []string{value, string(quoted[1 : len(quoted)-1])} {
		for _, shown := range []string{h.stdout.String(), h.stderr.String(), strings.Join(g.Bodies, "\n"), strings.Join(g.Log, "\n")} {
			if strings.Contains(shown, text) {
				h.t.Errorf("the value is in %q", shown)
			}
		}
	}
}

func assertUnwritten(t *testing.T, g *testfake.GitHub) {
	t.Helper()
	if len(g.Secrets) != 0 || len(g.Actions) != 0 || len(g.Dependabot) != 0 {
		t.Error("a secret was written to GitHub")
	}
}

func TestSetWritesAGitHubSecretToItsStore(t *testing.T) {
	for _, tc := range []struct{ name, secret, put, says string }{
		{depName, depSecret, "PUT /dependabot/secrets/PACKAGES_TOKEN", "Set acme-packages-token as the Dependabot secret PACKAGES_TOKEN of acme/widgets."},
		{envName, envSecret, "PUT /environments/release/secrets/RELEASE_TOKEN", "Set acme-release-token as the secret RELEASE_TOKEN in the release environment of acme/widgets."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, g := targetHarness(t, githubOnly)
			h.answer = ghValue + "\n"
			out := h.ok("set", "--name", tc.name)

			// The fake only stores what opens with that store's own key.
			got, other := g.Dependabot, g.Secrets
			if tc.secret == envSecret {
				got, other = g.Secrets, g.Dependabot
			}
			if got[tc.secret] != ghValue || len(other) != 0 {
				t.Errorf("stored %v, and %v in the other store", len(got), len(other))
			}
			if !slices.Equal(g.Log, []string{tc.put}) {
				t.Errorf("writes: %v", g.Log)
			}
			if !strings.Contains(out, tc.says) || !strings.Contains(out, "GitHub does not show a value again") {
				t.Errorf("stdout %q", out)
			}
			if len(h.api.Requests()) != 0 {
				t.Error("Cloudflare was asked about a GitHub secret")
			}
			assertNotSent(h, g, ghValue)
		})
	}
}

func TestSetRefusesAGitHubSecretThatIsThere(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	g.Dependabot[depSecret] = "old"
	h.refused([]string{"is already set", "use rotate"}, "set", "--name", depName)
	if h.asked != 0 || len(g.Log) != 0 || g.Dependabot[depSecret] != "old" {
		t.Error("it asked for a value or wrote")
	}
}

func TestSetRefusesAValueGitHubWillNotHold(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	h.answer = strings.Repeat("a", github.MaxSecretBytes+1)
	h.refused([]string{"over 49152 bytes"}, "set", "--name", depName)
	assertUnwritten(t, g)
}

// The limit is the target's own: this value fits Secrets Store and not GitHub.
func TestRotateRefusesAValueGitHubWillNotHold(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	g.Dependabot[depSecret] = "old"
	h.answer = strings.Repeat("a", github.MaxSecretBytes+1)
	h.refused([]string{"over 49152 bytes"}, "rotate", "--name", depName, "--confirm", depName)
	if len(g.Log) != 0 || g.Dependabot[depSecret] != "old" {
		t.Errorf("writes: %v", g.Log)
	}
}

func TestSetAutoGenerateBacksAGitHubSecretUpFirst(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	out := h.ok("set", "--name", depName, "--auto-generate")
	made := h.items["secretferry - "+depName]
	if made == "" || g.Dependabot[depSecret] != made || !strings.Contains(out, "read it back") {
		t.Errorf("stdout %q", out)
	}
	assertNotSent(h, g, made)
}

func TestSetFrom1PasswordOnAGitHubTarget(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	h.items["secretferry - "+depName] = ghValue
	h.ok("set", "--name", depName, "--source", "1password")
	if g.Dependabot[depSecret] != ghValue {
		t.Error("the item's value was not set")
	}
	assertNotSent(h, g, ghValue)
}

func TestRotateAGitHubSecretNeedsTheNameAgain(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	g.Dependabot[depSecret] = "old"
	h.answer = ghValue
	h.refused([]string{"--confirm " + depName}, "rotate", "--name", depName)
	if len(g.Log) != 0 || g.Dependabot[depSecret] != "old" || h.asked != 0 {
		t.Error("it asked or wrote without confirmation")
	}
	out := h.ok("rotate", "--name", depName, "--confirm", depName)
	if g.Dependabot[depSecret] != ghValue || !strings.Contains(out, "Rotated "+depName) {
		t.Errorf("stdout %q", out)
	}
	assertNotSent(h, g, ghValue)
}

func TestRotateRefusesAGitHubSecretThatIsNotThere(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	h.refused([]string{"is not set yet"}, "rotate", "--name", envName, "--confirm", envName)
	if h.asked != 0 || len(g.Log) != 0 {
		t.Error("it asked for a value or wrote")
	}
}

func TestProvisionAGitHubSecret(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	out := h.ok("provision", "--name", depName, "--name", envName)
	dep, env := h.items["secretferry - "+depName], h.items["secretferry - "+envName]
	if dep == "" || env == "" || g.Dependabot[depSecret] != dep || g.Secrets[envSecret] != env {
		t.Fatalf("stdout %q", out)
	}
	for _, want := range []string{"saved 'secretferry - " + depName + "'", "set as the Dependabot secret PACKAGES_TOKEN of acme/widgets."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q lacks %q", out, want)
		}
	}
	assertNotSent(h, g, dep)
	assertNotSent(h, g, env)

	g.Log = nil
	out = h.ok("provision", "--secret", "packages-token")
	if len(g.Log) != 0 || !strings.Contains(out, "is already set as the Dependabot secret") {
		t.Errorf("a second run: %v, %q", g.Log, out)
	}
}

func TestProvisionWritesNothingToGitHubWhenTheReadBackFails(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	h.breakReadback = true
	h.refused([]string{"does not match; stopped before GitHub."}, "provision", "--name", depName)
	if len(g.Log) != 0 {
		t.Errorf("writes: %v", g.Log)
	}
	assertUnwritten(t, g)
}

func TestAutoGenerateAndRotateStopWhenTheReadBackFails(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	h.breakReadback = true
	h.refused([]string{"stopped before GitHub."}, "set", "--name", depName, "--auto-generate")
	assertUnwritten(t, g)
}

func TestGitHubErrorsNameThePermissionAndWriteNothing(t *testing.T) {
	stores := []struct{ name, secrets, permission string }{
		{depName, "/dependabot/secrets", "Dependabot secrets, read and write"},
		{envName, "/environments/release/secrets", "Environments, read and write"},
	}
	commands := map[string][]string{"set": {"set"}, "rotate": {"rotate"}, "provision": {"provision"}}
	for _, store := range stores {
		for command, args := range commands {
			args = append(slices.Clone(args), "--name", store.name)
			if command == "rotate" {
				args = append(args, "--confirm", store.name)
			}
			check := func(label string, arrange func(*harness, *testfake.GitHub)) {
				t.Run(store.name+" "+command+" "+label, func(t *testing.T) {
					h, g := targetHarness(t, githubOnly)
					h.answer = ghValue
					arrange(h, g)
					h.refused([]string{store.permission}, args...)
					assertUnwritten(t, g)
					if h.asked != 0 || len(h.opCalls) != 0 {
						t.Error("it asked for a value or used 1Password first")
					}
				})
			}
			check("no token", func(h *harness, _ *testfake.GitHub) {
				h.envVars = map[string]string{}
				h.env.GHToken = func() (string, error) { return "", errors.New("no gh") }
			})
			for _, status := range []int{401, 403, 404} {
				check(fmt.Sprint(status), func(_ *harness, g *testfake.GitHub) {
					g.Fail, g.FailStatus = "GET "+store.secrets+"/public-key", status
				})
			}
		}

		// A token that can read and not write gets as far as the write.
		t.Run(store.name+" read only token", func(t *testing.T) {
			h, g := targetHarness(t, githubOnly)
			h.answer = ghValue
			g.Fail, g.FailStatus = "PUT "+store.secrets, 403
			h.refused([]string{"403", store.permission}, "set", "--name", store.name)
			assertUnwritten(t, g)
		})

		for _, command := range []string{"list", "check"} {
			for _, status := range []int{401, 403, 404} {
				t.Run(fmt.Sprintf("%s %s %d", store.name, command, status), func(t *testing.T) {
					h, g := targetHarness(t, githubOnly)
					g.Fail, g.FailStatus = "GET "+store.secrets, status
					h.refused([]string{store.permission}, command)
				})
			}
		}
	}
}

// Every target is opened before anything is made, so a refusal of the second leaves the first
// unsaved and unwritten.
func TestProvisionSavesAndWritesNothingWhenTheSecondStoreIsRefused(t *testing.T) {
	for _, tc := range []struct{ first, second, secrets, permission string }{
		{depName, envName, "/environments/release/secrets", "Environments, read and write"},
		{envName, depName, "/dependabot/secrets", "Dependabot secrets, read and write"},
	} {
		for _, status := range []int{401, 403, 404} {
			t.Run(fmt.Sprint(tc.second, " ", status), func(t *testing.T) {
				h, g := targetHarness(t, githubOnly)
				g.Fail, g.FailStatus = "GET "+tc.secrets+"/public-key", status
				h.refused([]string{tc.permission}, "provision", "--name", tc.first, "--name", tc.second)
				assertUnwritten(t, g)
				if len(g.Log) != 0 || len(h.items) != 0 || len(h.opCalls) != 0 {
					t.Errorf("writes %v, %d items, %d op calls", g.Log, len(h.items), len(h.opCalls))
				}
			})
		}
	}
}

func TestAnEchoedValueIsRedacted(t *testing.T) {
	quoted, err := json.Marshal(ghValue)
	if err != nil {
		t.Fatal(err)
	}
	for label, echoed := range map[string]string{"as sent": ghValue, "JSON-escaped": string(quoted), "around the token": "pre-" + ghToken + "-post"} {
		t.Run(label, func(t *testing.T) {
			h, g := targetHarness(t, githubOnly)
			value := ghValue
			if label == "around the token" {
				value = echoed
			}
			h.answer = value
			g.Fail, g.FailStatus, g.FailMessage = "PUT /dependabot/secrets", 422, "invalid value "+echoed
			h.refused([]string{"invalid value", "[redacted]"}, "set", "--name", depName)
			assertNotSent(h, g, value)
			if strings.Contains(h.stderr.String(), "SECRET") || strings.Contains(h.stderr.String(), "-post") {
				t.Errorf("part of the value is left: %q", h.stderr.String())
			}
		})
	}
}

func TestListPrintsGitHubNamesOnly(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	g.Dependabot[depSecret] = ghValue
	for i := range 100 {
		g.Dependabot[fmt.Sprintf("Z_%03d", i)] = "x"
	}
	out := h.ok("list")
	for _, want := range []string{
		"GitHub Dependabot secrets of acme/widgets:\n  PACKAGES_TOKEN\n  Z_000\n",
		"  Z_099\n",
		"GitHub secrets of the release environment of acme/widgets:\n  (none)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if len(h.api.Requests()) != 0 {
		t.Error("Cloudflare was asked")
	}
	assertNotSent(h, g, ghValue)
}

func TestCheckFlagsGitHubSecretsTheConfigurationDoesNotName(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	g.Dependabot[depSecret] = ghValue
	out := h.ok("check")
	if !strings.Contains(out, "All 1 GitHub Dependabot secrets of acme/widgets are in the configuration.") {
		t.Errorf("stdout %q", out)
	}
	g.Dependabot["STRAY"] = ghValue
	h.refused([]string{"1 of 2 GitHub Dependabot secrets of acme/widgets are not in the configuration."}, "check")
	if !strings.Contains(h.stdout.String(), "  STRAY\n") || strings.Contains(h.stdout.String(), "  "+depSecret) {
		t.Errorf("stdout %q", h.stdout.String())
	}
	assertNotSent(h, g, ghValue)
}

func TestADeployKeysSecretCountsAsDeclared(t *testing.T) {
	h, g := targetHarness(t, `{"secrets": [`+envEntry+`], "deployKeys": [
	  {"name": "release", "repository": "Acme/Widgets", "environment": "Release", "secret": "RELEASE_DEPLOY_KEY"}]}`)
	g.Secrets["RELEASE_DEPLOY_KEY"] = "x"
	h.ok("check")
}

func TestAMixedConfigurationListsAndChecksBoth(t *testing.T) {
	h, g := targetHarness(t, `{"cloudflare": {"accountId": "`+testfake.Account+`"},
	  "secrets": [{"kind": "signing-key", "name": "acme-signing-key"}, `+depEntry+`]}`)
	h.envVars["CLOUDFLARE_API_TOKEN"] = "tok"
	g.Dependabot[depSecret] = "x"
	h.answer = signingValue
	h.ok("set", "--name", "acme-signing-key")
	out := h.ok("list")
	if !strings.HasPrefix(out, "acme-signing-key\nGitHub Dependabot secrets of acme/widgets:\n  PACKAGES_TOKEN\n") {
		t.Errorf("stdout %q", out)
	}
	g.Dependabot["STRAY"] = "x"
	h.refused([]string{"GitHub Dependabot secrets"}, "check")
	if !strings.Contains(h.stdout.String(), "All 1 secrets in the store follow") {
		t.Errorf("stdout %q", h.stdout.String())
	}
}

func TestOnlyWritingCommandsAskForWriteAccess(t *testing.T) {
	h, _ := targetHarness(t, githubOnly)
	for command, writes := range map[string]bool{"set": true, "rotate": true, "provision": true, "list": false, "check": false} {
		text := strings.Join(strings.Fields(h.ok(command, "--help")), " ")
		if strings.Contains(text, "read and write") != writes || strings.Contains(text, "(read is enough)") == writes {
			t.Errorf("%s: %q", command, text)
		}
	}
}

func TestValidateShowsAGitHubTargetAndAsksForNoCloudflare(t *testing.T) {
	h, _ := targetHarness(t, githubOnly)
	out := h.ok("config", "validate")
	if !strings.Contains(out, "target:    GitHub, as the Dependabot secret PACKAGES_TOKEN of acme/widgets") || strings.Contains(out, "Cloudflare account") {
		t.Errorf("stdout %q", out)
	}
}

func TestAddSecretKeepsAGitHubTarget(t *testing.T) {
	h, _ := targetHarness(t, githubOnly)
	h.ok("config", "add-secret", "--kind", "other", "--template", "other-key")
	out := h.ok("config", "validate")
	for _, want := range []string{"Dependabot secret PACKAGES_TOKEN of acme/widgets", "secret RELEASE_TOKEN in the release environment of acme/widgets"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q lacks %q", out, want)
		}
	}
}

func TestTheExampleShowsGitHubTargetsAndKeepsTheRest(t *testing.T) {
	h, _ := targetHarness(t, githubOnly)
	h.config = "../../examples/secretferry.json"
	out := h.ok("config", "validate")
	for _, want := range []string{"Dependabot secret PACKAGES_TOKEN of acme/widgets", "secret API_TOKEN in the release environment of acme/widgets"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q lacks %q", out, want)
		}
	}
	// The tests' copy is the example without its GitHub entries.
	read := func(path string) (file map[string]any) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatal(err)
		}
		return file
	}
	real := read(h.config)
	real["secrets"] = slices.DeleteFunc(real["secrets"].([]any), func(s any) bool {
		target, _ := s.(map[string]any)["target"].(map[string]any)
		return target["type"] == "github"
	})
	a, _ := json.Marshal(real)
	b, _ := json.Marshal(read(example))
	if string(a) != string(b) {
		t.Errorf("the example and the tests' copy differ beyond the GitHub entries")
	}
}

func TestSetAndProvisionDoNotOverwriteASecretSetWhileTheyRan(t *testing.T) {
	h, g := targetHarness(t, githubOnly)
	h.env.ReadValue = func(string) (string, error) {
		g.Dependabot[depSecret] = "theirs"
		return ghValue, nil
	}
	h.refused([]string{"Nothing was written", "use rotate"}, "set", "--name", depName)
	if len(g.Log) != 0 || g.Dependabot[depSecret] != "theirs" || strings.Contains(h.stdout.String(), "Set ") {
		t.Errorf("writes %v, stdout %q", g.Log, h.stdout.String())
	}
	assertNotSent(h, g, ghValue)
}

func TestCheckFlagsASecretsStoreCopyOfAGitHubSecret(t *testing.T) {
	cloud := `{"cloudflare": {"accountId": "` + testfake.Account + `"}, "secrets": [{"kind": "signing-key", "name": "acme-signing-key"}, `
	h, _ := targetHarness(t, cloud+`{"kind": "packages-token", "name": "acme-packages-token"}]}`)
	h.envVars["CLOUDFLARE_API_TOKEN"] = "tok"
	h.answer = signingValue
	h.ok("set", "--name", depName)
	// The same secret, moved to GitHub.
	if err := os.WriteFile(h.config, []byte(cloud+depEntry+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.refused([]string{"1 of 1 secrets in Secrets Store belong to a GitHub target."}, "check")
	out := h.stdout.String()
	if out != "These secrets are in Secrets Store, but the configuration writes them to GitHub:\n  acme-packages-token\nAll 0 GitHub Dependabot secrets of acme/widgets are in the configuration.\n" {
		t.Errorf("stdout %q", out)
	}
	if strings.Contains(h.stderr.String(), "naming convention") {
		t.Errorf("stderr %q", h.stderr.String())
	}
}

const repoName = "acme-plan-token"

// A repository secret: the actions store with no environment.
const repoEntry = `{"kind": "plan-token", "name": "acme-plan-token", "generate": "base64-32",
  "target": {"type": "github", "repository": "acme/widgets", "store": "actions", "secret": "PLAN_TOKEN"}}`

const repoOnly = `{"onePassword": {"vault": "Acme"}, "secrets": [` + repoEntry + `]}`

func TestSetAndRotateARepositorySecret(t *testing.T) {
	h, g := targetHarness(t, repoOnly)
	h.answer = ghValue
	out := h.ok("set", "--name", repoName)
	if g.Actions["PLAN_TOKEN"] != ghValue || len(g.Secrets) != 0 || len(g.Dependabot) != 0 {
		t.Errorf("stored %v", g.Actions)
	}
	if !slices.Equal(g.Log, []string{"PUT /actions/secrets/PLAN_TOKEN"}) {
		t.Errorf("writes: %v", g.Log)
	}
	if !strings.Contains(out, "as the Actions repository secret PLAN_TOKEN of acme/widgets.") {
		t.Errorf("stdout %q", out)
	}
	if !strings.Contains(h.stderr.String(), "store actions, no environment (a repository secret), secret PLAN_TOKEN.") {
		t.Errorf("stderr %q", h.stderr.String())
	}
	assertNotSent(h, g, ghValue)

	g.Log = nil
	h.refused([]string{"is already set", "use rotate"}, "set", "--name", repoName)
	if len(g.Log) != 0 {
		t.Errorf("writes: %v", g.Log)
	}
	g.Actions["PLAN_TOKEN"], g.Log = "old", nil
	h.refused([]string{"--confirm " + repoName}, "rotate", "--name", repoName)
	if len(g.Log) != 0 || g.Actions["PLAN_TOKEN"] != "old" {
		t.Errorf("writes: %v", g.Log)
	}
	h.ok("rotate", "--name", repoName, "--confirm", repoName)
	if g.Actions["PLAN_TOKEN"] != ghValue {
		t.Error("not rotated")
	}
	assertNotSent(h, g, ghValue)
}

func TestProvisionARepositorySecretFrom1Password(t *testing.T) {
	h, g := targetHarness(t, repoOnly)
	h.breakReadback = true
	h.refused([]string{"stopped before GitHub."}, "provision", "--name", repoName)
	assertUnwritten(t, g)

	h, g = targetHarness(t, repoOnly)
	h.items["secretferry - "+repoName] = ghValue
	h.ok("provision", "--name", repoName)
	if g.Actions["PLAN_TOKEN"] != ghValue {
		t.Error("the item's value was not set")
	}
	g.Log = nil
	if out := h.ok("provision", "--name", repoName); len(g.Log) != 0 || !strings.Contains(out, "is already set as the Actions repository secret") {
		t.Errorf("a second run: %v, %q", g.Log, out)
	}
	assertNotSent(h, g, ghValue)
}

// The repository's secrets are listed and checked apart from an environment's and Dependabot's.
func TestListAndCheckRepositorySecrets(t *testing.T) {
	h, g := targetHarness(t, `{"secrets": [`+repoEntry+`,`+envEntry+`,`+depEntry+`],
	  "deployKeys": [{"name": "release", "repository": "acme/widgets", "environment": "release", "secret": "RELEASE_DEPLOY_KEY"}]}`)
	g.Actions["PLAN_TOKEN"], g.Dependabot[depSecret] = ghValue, ghValue
	out := h.ok("list")
	want := "GitHub Actions repository secrets of acme/widgets:\n  PLAN_TOKEN\nGitHub secrets of the release environment of acme/widgets:\n  (none)\n" +
		"GitHub Dependabot secrets of acme/widgets:\n  PACKAGES_TOKEN\n"
	if out != want {
		t.Errorf("stdout %q", out)
	}
	if out := h.ok("check"); !strings.Contains(out, "All 1 GitHub Actions repository secrets of acme/widgets are in the configuration.") {
		t.Errorf("stdout %q", out)
	}
	// A deploy key declares an environment secret, not a repository secret of its name.
	g.Actions["RELEASE_DEPLOY_KEY"] = "x"
	h.refused([]string{"1 of 2 GitHub Actions repository secrets of acme/widgets are not in the configuration."}, "check")
	if !strings.Contains(h.stdout.String(), "  RELEASE_DEPLOY_KEY\n") {
		t.Errorf("stdout %q", h.stdout.String())
	}
	assertNotSent(h, g, ghValue)
}

func TestARepositorySecretsErrorsNameThePermissionAndHideTheValue(t *testing.T) {
	const permission = "repository permission Secrets, read and write"
	for _, status := range []int{401, 403, 404} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			h, g := targetHarness(t, repoOnly)
			g.Fail, g.FailStatus = "GET /actions/secrets", status
			h.refused([]string{permission}, "set", "--name", repoName)
			h.refused([]string{permission}, "list")
			h.refused([]string{permission}, "check")
			if h.asked != 0 {
				t.Error("it asked for a value")
			}
			assertUnwritten(t, g)
		})
	}
	t.Run("no token", func(t *testing.T) {
		h, g := targetHarness(t, repoOnly)
		h.envVars = map[string]string{}
		h.env.GHToken = func() (string, error) { return "", errors.New("no gh") }
		h.refused([]string{permission}, "set", "--name", repoName)
		assertUnwritten(t, g)
	})
	t.Run("an echoed value", func(t *testing.T) {
		h, g := targetHarness(t, repoOnly)
		h.answer = ghValue
		g.Fail, g.FailStatus, g.FailMessage = "PUT /actions/secrets", 422, "invalid value "+ghValue
		h.refused([]string{"invalid value", "[redacted]"}, "set", "--name", repoName)
		assertNotSent(h, g, ghValue)
	})
}
