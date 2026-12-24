package app

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

const (
	// Fake: not a token of any account.
	packagesToken = "fake-classic-token-NEVER-SHOWN"
	packagesItem  = "secretferry - acme/widgets/dependabot/packages"
	tokenPage     = "https://github.com/settings/tokens/new?scopes=read:packages&description=packages" //nolint:gosec // an address, not a credential
)

type dependabot struct {
	*harness
	github *testfake.GitHub
	// opened is every address the browser was asked to open.
	opened []string
}

// dependabotHarness is the example configuration against a fake repository, at a terminal.
func dependabotHarness(t *testing.T) *dependabot {
	t.Helper()
	h, g := keyHarness(t)
	d := &dependabot{harness: h, github: g}
	h.answer = packagesToken + "\n"
	h.env.StdinIsTerminal = func() bool { return true }
	h.env.OpenBrowser = func(address string) error {
		d.opened = append(d.opened, address)
		return nil
	}
	return d
}

func (d *dependabot) set(args ...string) int {
	d.t.Helper()
	return d.run(append([]string{"dependabot-secret", "--key", "packages"}, args...)...)
}

// configure writes a configuration of its own and uses it.
func (d *dependabot) configure(text string) []string {
	d.t.Helper()
	path := filepath.Join(d.t.TempDir(), "secretferry.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		d.t.Fatal(err)
	}
	return []string{"--config", path}
}

// assertHidden fails if the value was printed, put in an argument or a URL, or sent in the clear.
func (d *dependabot) assertHidden() {
	d.t.Helper()
	d.assertNeverShown(packagesToken)
	for _, address := range d.opened {
		if strings.Contains(address, packagesToken) {
			d.t.Error("the value is in the address opened")
		}
	}
	for _, sent := range d.github.Bodies {
		if strings.Contains(sent, packagesToken) || strings.Contains(sent, base64.StdEncoding.EncodeToString([]byte(packagesToken))) {
			d.t.Error("the value was sent to GitHub unencrypted")
		}
	}
}

func (d *dependabot) assertNoWrite() {
	d.t.Helper()
	if len(d.github.Log) != 0 {
		d.t.Errorf("GitHub was written to: %v", d.github.Log)
	}
	for _, args := range d.opCalls {
		if args[1] == "create" {
			d.t.Error("1Password was written to")
		}
	}
}

func TestDependabotSecretSavesThePromptedValueThenSetsItEncrypted(t *testing.T) {
	d := dependabotHarness(t)
	var savedFirst bool
	// The item has to be there, and read back, by the time the secret is put.
	inner := d.env.OP
	d.env.OP = func(args []string, stdin string) (string, error) {
		if args[1] == "get" && d.items[packagesItem] != "" {
			savedFirst = len(d.github.Log) == 0
		}
		return inner(args, stdin)
	}
	if code := d.set(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if got := d.github.Dependabot["PACKAGES_TOKEN"]; got != packagesToken {
		t.Errorf("the secret decrypts to %q", got)
	}
	if got := strings.Join(d.github.Log, "|"); got != "PUT /dependabot/secrets/PACKAGES_TOKEN" {
		t.Errorf("requests %s", got)
	}
	if d.items[packagesItem] != packagesToken || !savedFirst {
		t.Errorf("saved %v, read back before GitHub %v", d.items[packagesItem] != "", savedFirst)
	}
	for _, want := range []string{"Set the Dependabot secret PACKAGES_TOKEN of acme/widgets.", "read it back"} {
		if !strings.Contains(d.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, d.stdout.String())
		}
	}
	if len(d.github.Secrets) != 0 {
		t.Error("an environment secret was set")
	}
	d.assertHidden()
}

func TestDependabotSecretReadsStandardInput(t *testing.T) {
	d := dependabotHarness(t)
	d.env.Stdin = strings.NewReader(packagesToken + "\n")
	if code := d.set("--source", "stdin"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if d.github.Dependabot["PACKAGES_TOKEN"] != packagesToken || d.items[packagesItem] != packagesToken || d.asked != 0 {
		t.Errorf("secret set %v, asked %d", d.github.Dependabot, d.asked)
	}
	if len(d.opened) != 0 || strings.Contains(d.stderr.String(), "tokens/new") {
		t.Errorf("a browser for standard input: %v", d.opened)
	}
	d.assertHidden()
}

func TestAFailedReadBackWritesNothingToGitHub(t *testing.T) {
	d := dependabotHarness(t)
	d.breakReadback = true
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "stopped before GitHub") {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if len(d.github.Log) != 0 || len(d.github.Dependabot) != 0 {
		t.Errorf("GitHub was written to: %v", d.github.Log)
	}
	d.assertHidden()
}

func TestAFailedSaveWritesNothingToGitHub(t *testing.T) {
	d := dependabotHarness(t)
	inner := d.env.OP
	d.env.OP = func(args []string, stdin string) (string, error) {
		if args[1] == "create" {
			return "", errors.New("signed out")
		}
		return inner(args, stdin)
	}
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "could not save") || len(d.github.Log) != 0 {
		t.Errorf("exit %d, stderr %q, requests %v", code, d.stderr.String(), d.github.Log)
	}
	d.assertHidden()
}

func TestAnItemAlreadyThereIsNeverOverwrittenNorAskedFor(t *testing.T) {
	d := dependabotHarness(t)
	d.items[packagesItem] = "older"
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "--source 1password") {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if d.asked != 0 || len(d.opened) != 0 || d.items[packagesItem] != "older" {
		t.Errorf("asked %d, opened %v", d.asked, d.opened)
	}
	d.assertNoWrite()
}

func TestDependabotSecretReadsTheConfiguredItem(t *testing.T) {
	for name, c := range map[string]struct {
		item string
		args func(*dependabot) []string
	}{
		"the default title": {packagesItem, func(*dependabot) []string { return []string{"--source", "1password"} }},
		"a named item": {"the shared token", func(d *dependabot) []string {
			return append(d.configure(`{"onePassword":{"vault":"Acme"},"dependabotSecrets":[{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN","onePasswordItem":"the shared token","scopes":["read:packages"]}]}`), "--source", "1password")
		}},
		"the configuration's source": {packagesItem, func(d *dependabot) []string {
			return d.configure(`{"source":"1password","onePassword":{"vault":"Acme"},"dependabotSecrets":[{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN","scopes":["read:packages"]}]}`)
		}},
	} {
		d := dependabotHarness(t)
		d.items[c.item] = packagesToken
		if code := d.set(c.args(d)...); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, d.stderr.String())
		}
		if d.github.Dependabot["PACKAGES_TOKEN"] != packagesToken || d.asked != 0 {
			t.Errorf("%s: secrets %d, asked %d", name, len(d.github.Dependabot), d.asked)
		}
		if len(d.opened) != 0 || strings.Contains(d.stderr.String(), "tokens/new") {
			t.Errorf("%s: a browser for 1Password: %v", name, d.opened)
		}
		for _, args := range d.opCalls {
			if args[1] != "get" || args[2] != c.item {
				t.Errorf("%s: op %v", name, args)
			}
		}
		d.assertHidden()
	}
}

func TestAMissingItemWritesNothing(t *testing.T) {
	d := dependabotHarness(t)
	if code := d.set("--source", "1password"); code != 1 || !strings.Contains(d.stderr.String(), packagesItem) {
		t.Errorf("exit %d, stderr %q", code, d.stderr.String())
	}
	d.assertNoWrite()
}

func TestAnExistingDependabotSecretIsLeftUnlessReplaced(t *testing.T) {
	d := dependabotHarness(t)
	d.github.Dependabot["PACKAGES_TOKEN"] = "old"
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "--replace") {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if d.github.Dependabot["PACKAGES_TOKEN"] != "old" || d.asked != 0 || len(d.opened) != 0 {
		t.Errorf("asked %d, opened %v", d.asked, d.opened)
	}
	d.assertNoWrite()

	if code := d.set("--replace"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if d.github.Dependabot["PACKAGES_TOKEN"] != packagesToken {
		t.Error("the secret was not replaced")
	}
	d.assertHidden()
}

func TestThePromptShowsAndOpensTheTokenPage(t *testing.T) {
	d := dependabotHarness(t)
	var shownFirst bool
	d.env.ReadValue = func(string) (string, error) {
		shownFirst = strings.Contains(d.stderr.String(), tokenPage) && len(d.opened) == 1
		return packagesToken, nil
	}
	if code := d.set(); code != 0 || !shownFirst {
		t.Fatalf("exit %d, shown before the prompt %v, stderr %q", code, shownFirst, d.stderr.String())
	}
	if !slices.Equal(d.opened, []string{tokenPage}) {
		t.Errorf("opened %v", d.opened)
	}
}

func TestABrowserThatDoesNotOpenDoesNotStopTheRun(t *testing.T) {
	d := dependabotHarness(t)
	d.env.OpenBrowser = func(string) error { return errors.New("no display") }
	if code := d.set(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if !strings.Contains(d.stderr.String(), tokenPage) || d.github.Dependabot["PACKAGES_TOKEN"] != packagesToken {
		t.Errorf("stderr %q", d.stderr.String())
	}
}

func TestNoBrowserWithoutScopesOrATerminal(t *testing.T) {
	for name, arrange := range map[string]func(*dependabot) []string{
		"no scopes": func(d *dependabot) []string {
			return d.configure(`{"onePassword":{"vault":"Acme"},"dependabotSecrets":[{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN"}]}`)
		},
		"no terminal": func(d *dependabot) []string {
			d.env.StdinIsTerminal = func() bool { return false }
			return nil
		},
	} {
		d := dependabotHarness(t)
		args := arrange(d)
		if code := d.set(args...); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, d.stderr.String())
		}
		if len(d.opened) != 0 || strings.Contains(d.stderr.String(), "tokens/new") {
			t.Errorf("%s: opened %v, stderr %q", name, d.opened, d.stderr.String())
		}
	}
}

func TestAnEchoingAPIDoesNotShowTheValue(t *testing.T) {
	d := dependabotHarness(t)
	d.github.Fail, d.github.FailStatus = "PUT /dependabot", 422
	d.github.FailMessage = "rejected " + packagesToken
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "rejected [redacted]") {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	if !strings.Contains(d.stderr.String(), "--source 1password") {
		t.Errorf("no way to finish: %q", d.stderr.String())
	}
	d.assertNeverShown(packagesToken)
}

func TestAnUnacceptableValueIsNotQuotedOrSaved(t *testing.T) {
	d := dependabotHarness(t)
	d.answer = packagesToken + strings.Repeat("x", 48*1024)
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "over") {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	d.assertNeverShown(packagesToken)
	d.assertNoWrite()

	d.answer = " \n"
	if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "empty") {
		t.Errorf("exit %d, stderr %q", code, d.stderr.String())
	}
	d.assertNoWrite()
}

func TestTheValueIsNeverAnArgument(t *testing.T) {
	for _, args := range [][]string{{packagesToken}, {"--value", packagesToken}, {"--key", packagesToken}, {"--source", packagesToken}} {
		d := dependabotHarness(t)
		full := append([]string{"dependabot-secret"}, args...)
		if args[0] != "--key" {
			full = append(full, "--key", "packages")
		}
		if code := d.run(full...); code != 1 {
			t.Errorf("%v: exit %d", args[0], code)
		}
		d.assertNeverShown(packagesToken)
		d.assertNoWrite()
	}
}

func TestARefusedTokenNamesThePermissionAndWritesNothing(t *testing.T) {
	refused := func(fail string, status int) func(*dependabot) {
		return func(d *dependabot) { d.github.Fail, d.github.FailStatus = fail, status }
	}
	for name, arrange := range map[string]func(*dependabot){
		"no token":          func(d *dependabot) { d.envVars = map[string]string{} },
		"401":               func(d *dependabot) { d.envVars["GH_TOKEN"] = "wrong" },
		"403 on the key":    refused("GET /dependabot/secrets/public-key", 403),
		"404 on the key":    refused("GET /dependabot/secrets/public-key", 404),
		"403 on the lookup": refused("GET /dependabot/secrets/PACKAGES_TOKEN", 403),
		"401 on the lookup": refused("GET /dependabot/secrets/PACKAGES_TOKEN", 401),
	} {
		d := dependabotHarness(t)
		arrange(d)
		if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "Dependabot secrets, read and write") {
			t.Errorf("%s: exit %d, stderr %q", name, code, d.stderr.String())
		}
		if d.asked != 0 {
			t.Errorf("%s: the value was asked for", name)
		}
		d.assertNoWrite()
	}
}

// A read-only token passes both reads, so GitHub refuses only the write.
func TestARefusedWriteNamesThePermissionAndSetsNothing(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		d := dependabotHarness(t)
		d.github.Fail, d.github.FailStatus = "PUT /dependabot", status
		if code := d.set(); code != 1 || !strings.Contains(d.stderr.String(), "Dependabot secrets, read and write") || len(d.github.Dependabot) != 0 {
			t.Errorf("%d: exit %d, stderr %q", status, code, d.stderr.String())
		}
		d.assertHidden()
	}
}

func TestWhichDependabotSecret(t *testing.T) {
	d := dependabotHarness(t)
	if code := d.run("dependabot-secret"); code != 1 || !strings.Contains(d.stderr.String(), "--key <name>") || !strings.Contains(d.stderr.String(), "packages") {
		t.Errorf("no --key: exit %d, stderr %q", code, d.stderr.String())
	}
	none := d.configure(`{"onePassword":{"vault":"Acme"}}`)
	if code := d.set(none...); code != 1 || !strings.Contains(d.stderr.String(), "declares no Dependabot secrets") {
		t.Errorf("none declared: exit %d, stderr %q", code, d.stderr.String())
	}
	noVault := d.configure(`{"dependabotSecrets":[{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN"}]}`)
	if code := d.set(noVault...); code != 1 || !strings.Contains(d.stderr.String(), "onePassword.vault") {
		t.Errorf("no vault: exit %d, stderr %q", code, d.stderr.String())
	}
	d.assertNoWrite()
}

func TestValidateDescribesDependabotSecrets(t *testing.T) {
	d := dependabotHarness(t)
	if code := d.run("config", "validate"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	for _, want := range []string{"Dependabot secrets:", "PACKAGES_TOKEN", "read:packages", packagesItem} {
		if !strings.Contains(d.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, d.stdout.String())
		}
	}
}

func TestAddSecretKeepsTheDependabotSecrets(t *testing.T) {
	d := dependabotHarness(t)
	args := d.configure(`{"onePassword":{"vault":"Acme"},"dependabotSecrets":[{"name":"packages","repository":"acme/widgets","secret":"PACKAGES_TOKEN","onePasswordItem":"the shared token","scopes":["read:packages","repo"]}]}`)
	if code := d.run(append([]string{"config", "add-secret", "--kind", "k", "--template", "acme-key"}, args...)...); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, d.stderr.String())
	}
	written, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"dependabotSecrets"`, `"onePasswordItem": "the shared token"`, `"scopes": ["read:packages", "repo"]`, `"secret": "PACKAGES_TOKEN"`} {
		if !strings.Contains(string(written), want) {
			t.Errorf("the file lost %s:\n%s", want, written)
		}
	}
}

func TestTheRealProcessHasABrowserOpener(t *testing.T) {
	if DefaultEnv("test").OpenBrowser == nil {
		t.Error("the released program would never try to open the token page")
	}
}
