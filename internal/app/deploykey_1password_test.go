package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

const itemName = "acme release deploy key"

// itemHarness is a repository, a fake vault and a configuration whose deploy key names an item.
func itemHarness(t *testing.T, extra string) (*harness, *testfake.GitHub, *testfake.OnePassword) {
	t.Helper()
	h, g := keyHarness(t)
	op := &testfake.OnePassword{}
	h.env.OP = op.Run
	path := filepath.Join(t.TempDir(), "secretferry.json")
	config := `{"onePassword":{"vault":"Acme"},"deployKeys":[{"name":"release","repository":"acme/widgets","environment":"release","secret":"RELEASE_DEPLOY_KEY","title":"release","onePasswordItem":"` + itemName + `"` + extra + `}]}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	h.config = path
	return h, g, op
}

func (h *harness) itemKey(args ...string) int {
	h.t.Helper()
	return h.deployKey(append([]string{"--config", h.config}, args...)...)
}

func assertKeptFromView(t *testing.T, h *harness, g *testfake.GitHub, op *testfake.OnePassword) {
	t.Helper()
	assertNoPrivateKey(t, h, g)
	shown := h.stdout.String() + h.stderr.String() + strings.Join(op.Calls, "\n") + strings.Join(g.Bodies, "\n")
	for _, item := range op.Items {
		if body := strings.Split(item.Private, "\n")[1]; strings.Contains(shown, body) {
			t.Error("the item's private key was shown, sent or put in an argument")
		}
	}
}

func TestDeployKeyUsesTheKeyInTheItem(t *testing.T) {
	h, g, op := itemHarness(t, "")
	item := testfake.NewSSHItem(itemName)
	op.Add(item)
	if code := h.itemKey(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if len(g.Keys) != 1 || g.Keys[0].Key != item.Public || publicOf(t, g.Secrets["RELEASE_DEPLOY_KEY"]) != item.Public {
		t.Errorf("deploy keys %+v", g.Keys)
	}
	if strings.Contains(strings.Join(op.Calls, "|"), "create") || !strings.Contains(h.stdout.String(), "is the copy") {
		t.Errorf("calls %v, stdout %q", op.Calls, h.stdout.String())
	}
	assertKeptFromView(t, h, g, op)

	// Again: the key is registered already, so only the secret is set and nothing is deleted.
	g.Log = nil
	if code := h.itemKey("--replace"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if got := strings.Join(g.Log, "|"); got != "PUT /environments/release/secrets/RELEASE_DEPLOY_KEY" || len(g.Keys) != 1 {
		t.Errorf("requests %s, keys %+v", got, g.Keys)
	}
	assertKeptFromView(t, h, g, op)
}

func TestValidateShowsTheItem(t *testing.T) {
	h, _, op := itemHarness(t, `,"createItem":true`)
	h.stdout.Reset()
	if code := h.runPlain("config", "validate", "--config", h.config); code != 0 || !strings.Contains(h.stdout.String(), itemName+" (generated if there is none)") || len(op.Calls) != 0 {
		t.Errorf("exit %d, stdout %q", code, h.stdout.String())
	}
}

// A stale item: it is there, and GitHub has a different key under the title.
func TestReplaceWithAStaleItemSaysItsKeyIsUsed(t *testing.T) {
	for _, extra := range []string{"", `,"createItem":true`} {
		h, g, op := itemHarness(t, extra)
		stale := testfake.NewSSHItem(itemName)
		op.Add(stale)
		g.AddKey("release")
		g.Secrets["RELEASE_DEPLOY_KEY"] = "old"
		if code := h.itemKey(); code != 1 || len(g.Log) != 0 {
			t.Fatalf("without --replace: exit %d, requests %v", code, g.Log)
		}

		g.Fail = "POST /keys"
		if code := h.itemKey("--replace"); code != 1 || !strings.Contains(h.stderr.String(), "not on GitHub") {
			t.Errorf("exit %d, stderr %q", code, h.stderr.String())
		}
		if g.Secrets["RELEASE_DEPLOY_KEY"] != "old" || len(g.Keys) != 1 {
			t.Errorf("changed: keys %+v", g.Keys)
		}

		g.Fail = ""
		if code := h.itemKey("--replace"); code != 0 || !strings.Contains(h.stdout.String(), "No new key was made") {
			t.Fatalf("exit %d, stdout %q", code, h.stdout.String())
		}
		if len(op.Items) != 1 || len(g.Keys) != 1 || g.Keys[0].Key != stale.Public || publicOf(t, g.Secrets["RELEASE_DEPLOY_KEY"]) != stale.Public {
			t.Errorf("%d items, keys %+v", len(op.Items), g.Keys)
		}
		if code := h.itemKey("--check"); code != 0 {
			t.Errorf("check: exit %d, stderr %q", code, h.stderr.String())
		}
		assertKeptFromView(t, h, g, op)
	}
}

func TestDeployKeyHasTheItemGeneratedBeforeGitHubIsWritten(t *testing.T) {
	h, g, op := itemHarness(t, `,"createItem":true`)
	g.AddKey("release")
	if code := h.itemKey("--replace"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if len(op.Items) != 1 || len(g.Keys) != 1 || g.Keys[0].Key != op.Items[0].Public {
		t.Errorf("%d items, keys %+v", len(op.Items), g.Keys)
	}
	assertKeptFromView(t, h, g, op)
}

func TestDeployKeyWritesNothingToGitHubWhenTheItemFails(t *testing.T) {
	mismatched := testfake.NewSSHItem(itemName)
	mismatched.Public = testfake.NewSSHItem("other").Public
	broken := testfake.NewSSHItem(itemName)
	broken.Private = "not a key"
	for name, c := range map[string]struct {
		extra   string
		arrange func(*testfake.OnePassword)
		want    string
	}{
		"no item":          {"", func(*testfake.OnePassword) {}, "createItem"},
		"op cannot list":   {`,"createItem":true`, func(o *testfake.OnePassword) { o.Fail = "item list" }, "signed in"},
		"it cannot create": {`,"createItem":true`, func(o *testfake.OnePassword) { o.Fail = "item create" }, "write access"},
		"no read-back":     {`,"createItem":true`, func(o *testfake.OnePassword) { o.Fail = "item get" }, "could not read"},
		"two items": {"", func(o *testfake.OnePassword) {
			o.Add(testfake.NewSSHItem(itemName))
			o.Add(testfake.NewSSHItem(itemName))
		}, "more than one"},
		"halves differ":     {"", func(o *testfake.OnePassword) { o.Add(mismatched) }, "do not match"},
		"not a private key": {"", func(o *testfake.OnePassword) { o.Add(broken) }, "cannot be used"},
	} {
		h, g, op := itemHarness(t, c.extra)
		c.arrange(op)
		if code := h.itemKey(); code != 1 || !strings.Contains(h.stderr.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if len(g.Log) != 0 {
			t.Errorf("%s: changed %v", name, g.Log)
		}
		if name == "op cannot list" && len(op.Items) != 0 {
			t.Errorf("%s: made an item", name)
		}
	}
}

func TestDeployKeyRefusesAnItemKeyRegisteredAnotherWay(t *testing.T) {
	for name, c := range map[string]struct {
		title    string
		readOnly bool
		want     string
	}{
		"another title": {"by hand", true, `"by hand"`},
		"other access":  {"release", false, "read and write"},
	} {
		h, g, op := itemHarness(t, "")
		item := testfake.NewSSHItem(itemName)
		op.Add(item)
		g.AddPublicKey(c.title, item.Public, c.readOnly)
		if code := h.itemKey("--replace"); code != 1 || !strings.Contains(h.stderr.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if len(g.Log) != 0 {
			t.Errorf("%s: changed %v", name, g.Log)
		}
	}
}

func TestDeployKeyCheckReadsOnlyThePublicKey(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(*testfake.GitHub, string)
		code    int
		want    string
	}{
		"match":         {func(g *testfake.GitHub, k string) { g.AddPublicKey("release", k, true) }, 0, "matches"},
		"with a stray":  {func(g *testfake.GitHub, k string) { g.AddKey("release"); g.AddPublicKey("release", k, true) }, 0, "1 other"},
		"nothing there": {func(*testfake.GitHub, string) {}, 1, "no deploy key titled"},
		"another key":   {func(g *testfake.GitHub, _ string) { g.AddKey("release") }, 1, "is not the key"},
		"another title": {func(g *testfake.GitHub, k string) { g.AddPublicKey("by hand", k, true) }, 1, `"by hand"`},
		"can push":      {func(g *testfake.GitHub, k string) { g.AddPublicKey("release", k, false) }, 1, "says read only"},
	} {
		h, g, op := itemHarness(t, `,"createItem":true`)
		item := testfake.NewSSHItem(itemName)
		op.Add(item)
		c.arrange(g, item.Public)
		code := h.itemKey("--check")
		if shown := h.stdout.String() + h.stderr.String(); code != c.code || !strings.Contains(shown, c.want) {
			t.Errorf("%s: exit %d, output %q", name, code, shown)
		}
		calls := strings.Join(op.Calls, "|")
		if len(g.Log) != 0 || strings.Contains(calls, "private") || strings.Contains(calls, "--reveal") || strings.Contains(calls, "create") {
			t.Errorf("%s: requests %v, calls %s", name, g.Log, calls)
		}
	}
}

func TestDeployKeyCheckNeedsAnItemThatExists(t *testing.T) {
	h, _, op := itemHarness(t, `,"createItem":true`)
	if code := h.itemKey("--check"); code != 1 || len(op.Items) != 0 {
		t.Errorf("exit %d, %d items", code, len(op.Items))
	}
	if code := h.itemKey("--check", "--replace"); code != 1 || !strings.Contains(h.stderr.String(), "not both") {
		t.Errorf("exit %d, stderr %q", code, h.stderr.String())
	}
	plain, _ := keyHarness(t)
	if code := plain.deployKey("--check"); code != 1 || !strings.Contains(plain.stderr.String(), "onePasswordItem") {
		t.Errorf("exit %d, stderr %q", code, plain.stderr.String())
	}
}
