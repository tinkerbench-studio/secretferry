package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

const (
	keyTitle = "secretferry: release/RELEASE_DEPLOY_KEY"
	keyWhere = "the secret RELEASE_DEPLOY_KEY in the release environment of acme/widgets"
)

// keyHarness is the example configuration against a fake repository.
func keyHarness(t *testing.T) (*harness, *testfake.GitHub) {
	t.Helper()
	h := newHarness(t, testfake.Options{})
	g := testfake.NewGitHub("acme/widgets", "release", "gh-token")
	t.Cleanup(g.Server.Close)
	h.env.GitHubURL = g.Server.URL
	h.envVars = map[string]string{"GH_TOKEN": "gh-token"}
	return h, g
}

func (h *harness) deployKey(args ...string) int {
	h.t.Helper()
	return h.run(append([]string{"deploy-key", "--key", "release"}, args...)...)
}

// assertNoPrivateKey fails if the private key, or any line of it, was printed or sent unencrypted.
func assertNoPrivateKey(t *testing.T, h *harness, g *testfake.GitHub) {
	t.Helper()
	shown := h.stdout.String() + h.stderr.String()
	sent := strings.Join(g.Bodies, "\n")
	for _, text := range []string{shown, sent} {
		if strings.Contains(text, "PRIVATE KEY") {
			t.Error("the private key was shown or sent in the clear")
		}
		for _, value := range g.Secrets {
			for _, line := range strings.Split(value, "\n") {
				if len(line) > 20 && !strings.HasPrefix(line, "-----") && strings.Contains(text, line) {
					t.Error("part of the private key was shown or sent in the clear")
				}
			}
		}
	}
}

// publicOf is the authorized_keys line of the key a secret holds.
func publicOf(t *testing.T, private string) string {
	t.Helper()
	signer, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		t.Fatal("the secret does not hold a private key that loads")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

func titles(g *testfake.GitHub) []string {
	var out []string
	for _, k := range g.Keys {
		out = append(out, k.Title)
	}
	return out
}

func TestDeployKeyPutsEachHalfWhereItBelongs(t *testing.T) {
	h, g := keyHarness(t)
	if code := h.deployKey(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	value := g.Secrets["RELEASE_DEPLOY_KEY"]
	if strings.Contains(value, "\r") || !strings.HasSuffix(value, "-----END OPENSSH PRIVATE KEY-----\n") {
		t.Error("the secret needs LF line endings and a final newline")
	}
	if len(g.Keys) != 1 || g.Keys[0].Title != keyTitle || g.Keys[0].ReadOnly || g.Keys[0].Key != publicOf(t, value) {
		t.Errorf("deploy keys %+v", g.Keys)
	}
	for _, want := range []string{keyTitle, "(read and write)", "Set " + keyWhere + "."} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, h.stdout.String())
		}
	}
	assertNoPrivateKey(t, h, g)
	if len(h.opCalls) != 0 || h.asked != 0 {
		t.Error("deploy-key has no use for 1Password or a prompt")
	}
}

func TestDeployKeyIsReadOnlyUnlessTheConfigurationSaysWrite(t *testing.T) {
	h, g := keyHarness(t)
	path := filepath.Join(t.TempDir(), "secretferry.json")
	config := `{"deployKeys":[{"name":"release","repository":"acme/widgets","environment":"release","secret":"RELEASE_DEPLOY_KEY"}]}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	h.stdout.Reset()
	if code := h.runPlain("deploy-key", "--key", "release", "--config", path); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if len(g.Keys) != 1 || !g.Keys[0].ReadOnly {
		t.Errorf("deploy keys %+v", g.Keys)
	}
}

func TestDeployKeyChangesNothingThatIsThereWithoutReplace(t *testing.T) {
	for name, arrange := range map[string]func(*testfake.GitHub){
		"the secret is set":  func(g *testfake.GitHub) { g.Secrets["RELEASE_DEPLOY_KEY"] = "old" },
		"the title is taken": func(g *testfake.GitHub) { g.AddKey(keyTitle) },
	} {
		h, g := keyHarness(t)
		arrange(g)
		if code := h.deployKey(); code != 1 || !strings.Contains(h.stderr.String(), "--replace") || !strings.Contains(h.stderr.String(), "Nothing was changed") {
			t.Errorf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if len(g.Log) != 0 {
			t.Errorf("%s: changed %v", name, g.Log)
		}
	}
}

func TestReplaceAddsThenSetsThenDeletesOnlyKeysWithTheTitle(t *testing.T) {
	h, g := keyHarness(t)
	// More than a page of other people's keys, and one of ours after them.
	for i := 0; i < 100; i++ {
		g.AddKey("someone else's")
	}
	g.AddKey(keyTitle)
	g.Secrets["RELEASE_DEPLOY_KEY"] = "old"
	if code := h.deployKey("--replace"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	want := "POST /keys|PUT /environments/release/secrets/RELEASE_DEPLOY_KEY|DELETE /keys/101"
	if got := strings.Join(g.Log, "|"); got != want {
		t.Errorf("requests %s, want %s", got, want)
	}
	if len(g.Keys) != 101 || g.Keys[100].Key != publicOf(t, g.Secrets["RELEASE_DEPLOY_KEY"]) {
		t.Errorf("%d keys", len(g.Keys))
	}
	assertNoPrivateKey(t, h, g)
}

func TestReplaceSaysWhenAnOlderKeyMayHaveAnotherTitle(t *testing.T) {
	h, g := keyHarness(t)
	g.AddKey("made by hand")
	g.Secrets["RELEASE_DEPLOY_KEY"] = "old"
	if code := h.deployKey("--replace"); code != 0 || !strings.Contains(h.stdout.String(), "under another one") {
		t.Errorf("exit %d, stdout %q", code, h.stdout.String())
	}
	if got := titles(g); len(got) != 2 || got[0] != "made by hand" {
		t.Errorf("titles %v", got)
	}
}

func TestAFailedRunKeepsTheOldKeyAndRunningAgainFinishes(t *testing.T) {
	for _, fail := range []string{"POST /keys", "PUT /environments", "DELETE /keys"} {
		h, g := keyHarness(t)
		g.AddKey(keyTitle)
		g.Secrets["RELEASE_DEPLOY_KEY"] = "old"
		g.Fail = fail
		if code := h.deployKey("--replace"); code != 1 {
			t.Fatalf("%s: exit %d", fail, code)
		}
		if g.Keys[0].ID != 1 {
			t.Errorf("%s: the old key is gone", fail)
		}
		if changed := g.Secrets["RELEASE_DEPLOY_KEY"] != "old"; changed != (fail == "DELETE /keys") {
			t.Errorf("%s: secret changed = %v", fail, changed)
		}
		if fail != "POST /keys" && !strings.Contains(h.stderr.String(), "--replace") {
			t.Errorf("%s: stderr %q", fail, h.stderr.String())
		}
		assertNoPrivateKey(t, h, g)

		g.Fail = ""
		if code := h.deployKey("--replace"); code != 0 {
			t.Fatalf("%s, again: exit %d, stderr %q", fail, code, h.stderr.String())
		}
		if len(g.Keys) != 1 || g.Keys[0].Key != publicOf(t, g.Secrets["RELEASE_DEPLOY_KEY"]) {
			t.Errorf("%s, again: keys %+v", fail, g.Keys)
		}
	}
}

func TestDeployKeyStopsBeforeChangingAnythingWhenItCannotFinish(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(*harness, *testfake.GitHub)
		want    string
	}{
		"no environment": {func(_ *harness, g *testfake.GitHub) { g.Environment = "other" }, "Create the environment"},
		"bad token":      {func(h *harness, _ *testfake.GitHub) { h.envVars["GH_TOKEN"] = "wrong" }, "Bad credentials"},
		"no token":       {func(h *harness, _ *testfake.GitHub) { h.envVars = map[string]string{} }, "gh auth login"},
	} {
		h, g := keyHarness(t)
		c.arrange(h, g)
		if code := h.deployKey(); code != 1 || !strings.Contains(h.stderr.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if len(g.Log) != 0 {
			t.Errorf("%s: changed %v", name, g.Log)
		}
	}
}

func TestDeployKeyBorrowsTheGhLogin(t *testing.T) {
	h, _ := keyHarness(t)
	h.envVars = map[string]string{}
	h.env.GHToken = func() (string, error) { return "gh-token\r\n", nil }
	if code := h.deployKey(); code != 0 || !strings.Contains(h.stderr.String(), "gh auth token") {
		t.Errorf("exit %d, stderr %q", code, h.stderr.String())
	}
}

func TestDeployKeyQuotesNoWordItDoesNotKnow(t *testing.T) {
	const word = "WORD-THAT-MIGHT-BE-THE-VALUE"
	for _, args := range [][]string{
		{"deploy-key"},
		{"deploy-key", "--key", word},
		{"deploy-key", "--key", "release", word},
		{"deploy-key", "--" + word},
	} {
		h, g := keyHarness(t)
		if code := h.run(args...); code != 1 || strings.Contains(h.stderr.String()+h.stdout.String(), word) {
			t.Errorf("%v: exit %d, stderr %q", args, code, h.stderr.String())
		}
		if len(g.Log) != 0 {
			t.Errorf("%v: changed %v", args, g.Log)
		}
	}
}

func TestValidateShowsDeployKeysAndAddSecretKeepsThem(t *testing.T) {
	h, _ := keyHarness(t)
	source, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "secretferry.json")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	h.stdout.Reset()
	if code := h.runPlain("config", "add-secret", "--config", path, "--kind", "extra", "--template", "extra-key"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	h.stdout.Reset()
	if code := h.runPlain("config", "validate", "--config", path); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	for _, want := range []string{"Deploy keys:", "acme/widgets (read and write)", "RELEASE_DEPLOY_KEY in the release environment", keyTitle} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("validate lacks %q:\n%s", want, h.stdout.String())
		}
	}
}
