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
		// The first line of the key itself, or the whole value when it is not PEM.
		body := item.Private
		if lines := strings.Split(item.Private, "\n"); len(lines) > 1 {
			body = lines[1]
		}
		if strings.Contains(shown, body) {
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
	h, _, op := itemHarness(t, "")
	h.stdout.Reset()
	if code := h.runPlain("config", "validate", "--config", h.config); code != 0 || !strings.Contains(h.stdout.String(), itemName) || len(op.Calls) != 0 {
		t.Errorf("exit %d, stdout %q", code, h.stdout.String())
	}
}

// A stale item: it is there, and GitHub has a different key under the title.
func TestReplaceWithAStaleItemSaysItsKeyIsUsed(t *testing.T) {
	for _, flags := range [][]string{nil, {"--auto-generate"}} {
		h, g, op := itemHarness(t, "")
		stale := testfake.NewSSHItem(itemName)
		op.Add(stale)
		g.AddKey("release")
		g.Secrets["RELEASE_DEPLOY_KEY"] = "old"
		if code := h.itemKey(); code != 1 || len(g.Log) != 0 {
			t.Fatalf("without --replace: exit %d, requests %v", code, g.Log)
		}
		if shown := h.stderr.String(); !strings.Contains(shown, "the key in the 1Password item") || !strings.Contains(shown, "--replace and the same flags") || strings.Contains(shown, "new key") {
			t.Errorf("without --replace: stderr %q", shown)
		}

		g.Fail = "POST /keys"
		if code := h.itemKey(append([]string{"--replace"}, flags...)...); code != 1 || !strings.Contains(h.stderr.String(), "was not added to acme/widgets") {
			t.Errorf("exit %d, stderr %q", code, h.stderr.String())
		}
		if g.Secrets["RELEASE_DEPLOY_KEY"] != "old" || len(g.Keys) != 1 {
			t.Errorf("changed: keys %+v", g.Keys)
		}

		g.Fail = ""
		if code := h.itemKey(append([]string{"--replace"}, flags...)...); code != 0 || !strings.Contains(h.stdout.String(), "No new key was made") {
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
	h, g, op := itemHarness(t, "")
	g.AddKey("release")
	if code := h.itemKey("--replace", "--auto-generate"); code != 0 {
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
		flag    string
		arrange func(*testfake.OnePassword)
		want    string
	}{
		"no item":          {"", func(*testfake.OnePassword) {}, "--auto-generate"},
		"op cannot list":   {"--auto-generate", func(o *testfake.OnePassword) { o.Fail = "item list" }, "signed in"},
		"it cannot create": {"--auto-generate", func(o *testfake.OnePassword) { o.Fail = "item create" }, "write access"},
		"no read-back":     {"--auto-generate", func(o *testfake.OnePassword) { o.Fail = "item get" }, "could not read"},
		"two items": {"", func(o *testfake.OnePassword) {
			o.Add(testfake.NewSSHItem(itemName))
			o.Add(testfake.NewSSHItem(itemName))
		}, "more than one"},
		"halves differ":     {"", func(o *testfake.OnePassword) { o.Add(mismatched) }, "do not match"},
		"not a private key": {"", func(o *testfake.OnePassword) { o.Add(broken) }, "cannot be used"},
	} {
		h, g, op := itemHarness(t, "")
		c.arrange(op)
		flags := []string{}
		if c.flag != "" {
			flags = append(flags, c.flag)
		}
		if code := h.itemKey(flags...); code != 1 || !strings.Contains(h.stderr.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if len(g.Log) != 0 {
			t.Errorf("%s: changed %v", name, g.Log)
		}
		if name == "no read-back" && !strings.Contains(h.stdout.String(), "1Password generated a key") {
			t.Errorf("%s: stdout %q", name, h.stdout.String())
		}
		if name == "op cannot list" && len(op.Items) != 0 {
			t.Errorf("%s: made an item", name)
		}
		assertKeptFromView(t, h, g, op)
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
		assertKeptFromView(t, h, g, op)
	}
}

func TestDeployKeyCheckReadsOnlyThePublicKey(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(*testfake.GitHub, string)
		code    int
		want    string
	}{
		"match":         {func(g *testfake.GitHub, k string) { g.AddPublicKey("release", k, true) }, 0, "matches"},
		"with a stray":  {func(g *testfake.GitHub, k string) { g.AddKey("release"); g.AddPublicKey("release", k, true) }, 1, "1 other deploy key(s)"},
		"nothing there": {func(*testfake.GitHub, string) {}, 1, "no deploy key titled"},
		"another key":   {func(g *testfake.GitHub, _ string) { g.AddKey("release") }, 1, "is not the key"},
		"another title": {func(g *testfake.GitHub, k string) { g.AddPublicKey("by hand", k, true) }, 1, `"by hand"`},
		"can push":      {func(g *testfake.GitHub, k string) { g.AddPublicKey("release", k, false) }, 1, "says read only"},
	} {
		h, g, op := itemHarness(t, "")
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
	h, _, op := itemHarness(t, "")
	if code := h.itemKey("--check"); code != 1 || len(op.Items) != 0 {
		t.Errorf("exit %d, %d items", code, len(op.Items))
	}
	for _, other := range []string{"--replace", "--auto-generate"} {
		if code := h.itemKey("--check", other); code != 1 || !strings.Contains(h.stderr.String(), "changes nothing") {
			t.Errorf("%s: exit %d, stderr %q", other, code, h.stderr.String())
		}
	}
	// With no onePasswordItem, --check looks for the item at the default title.
	plain, _ := keyHarness(t)
	plain.env.OP = (&testfake.OnePassword{}).Run
	if code := plain.deployKey("--check"); code != 1 || !strings.Contains(plain.stderr.String(), "'secretferry - acme/widgets/release'") {
		t.Errorf("exit %d, stderr %q", code, plain.stderr.String())
	}
}

// A deploy key with no onePasswordItem opts in as a secret does, and its title follows
// onePassword.itemTitle.
func TestDeployKeyOptsIntoOnePasswordAsASecretDoes(t *testing.T) {
	const title = "secretferry - acme/widgets/release"
	for name, c := range map[string]struct {
		top   string
		flags []string
	}{
		"the flags":   {"", []string{"--source", "1password", "--auto-generate"}},
		"auto alone":  {"", []string{"--auto-generate"}},
		"the default": {`"source":"1password",`, []string{"--auto-generate"}},
	} {
		h, g := keyHarness(t)
		op := &testfake.OnePassword{}
		h.env.OP = op.Run
		h.config = filepath.Join(t.TempDir(), "secretferry.json")
		config := `{` + c.top + `"onePassword":{"vault":"Acme"},"deployKeys":[{"name":"release","repository":"acme/widgets","environment":"release","secret":"RELEASE_DEPLOY_KEY"}]}`
		if err := os.WriteFile(h.config, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		if code := h.itemKey(c.flags...); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if len(op.Items) != 1 || op.Items[0].Title != title || len(g.Keys) != 1 || g.Keys[0].Key != op.Items[0].Public {
			t.Errorf("%s: items %d, keys %+v", name, len(op.Items), g.Keys)
		}
		if code := h.itemKey("--check"); code != 0 {
			t.Errorf("%s, check: exit %d, stderr %q", name, code, h.stderr.String())
		}
		assertKeptFromView(t, h, g, op)
	}
	for _, source := range []string{"prompt", "stdin"} {
		h, g, op := itemHarness(t, "")
		if code := h.itemKey("--source", source); code != 1 || len(g.Log) != 0 || len(op.Calls) != 0 {
			t.Errorf("--source %s: exit %d", source, code)
		}
	}
}

// plainHarness is a deploy key with no onePasswordItem, under these top-level settings.
func plainHarness(t *testing.T, top string) (*harness, *testfake.GitHub, *testfake.OnePassword) {
	t.Helper()
	h, g := keyHarness(t)
	op := &testfake.OnePassword{}
	h.env.OP = op.Run
	h.config = filepath.Join(t.TempDir(), "secretferry.json")
	config := `{` + top + `,"deployKeys":[{"name":"release","repository":"acme/widgets","environment":"release","secret":"RELEASE_DEPLOY_KEY"}]}`
	if err := os.WriteFile(h.config, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, g, op
}

// --source 1password, or the configuration's "source", opts in by itself: the item's key is
// used, and a missing item stops the run.
func TestDeployKeySourceAloneUsesTheItem(t *testing.T) {
	for name, c := range map[string]struct {
		top   string
		flags []string
	}{
		"the flag":    {`"onePassword":{"vault":"Acme"}`, []string{"--source", "1password"}},
		"the default": {`"source":"1password","onePassword":{"vault":"Acme"}`, nil},
	} {
		h, g, op := plainHarness(t, c.top)
		if code := h.itemKey(c.flags...); code != 1 || !strings.Contains(h.stderr.String(), "--auto-generate") || len(g.Log) != 0 || len(op.Items) != 0 {
			t.Errorf("%s, no item: exit %d, requests %v, stderr %q", name, code, g.Log, h.stderr.String())
		}
		item := testfake.NewSSHItem("secretferry - acme/widgets/release")
		op.Add(item)
		if code := h.itemKey(c.flags...); code != 0 || !strings.Contains(h.stdout.String(), "No new key was made") {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", name, code, h.stdout.String(), h.stderr.String())
		}
		if len(g.Keys) != 1 || g.Keys[0].Key != item.Public || publicOf(t, g.Secrets["RELEASE_DEPLOY_KEY"]) != item.Public {
			t.Errorf("%s: keys %+v", name, g.Keys)
		}
		assertKeptFromView(t, h, g, op)
	}
}

// The title is onePassword.itemTitle's, and an SSH Key item of another title is not it.
func TestDeployKeyTakesOnlyTheItemWithItsTitle(t *testing.T) {
	const top = `"onePassword":{"vault":"Acme","itemTitle":"key for {name}"}`
	const title = "key for acme/widgets/release"
	h, g, op := plainHarness(t, top)
	other := testfake.NewSSHItem("secretferry - acme/widgets/release")
	op.Add(other)
	if code := h.itemKey("--source", "1password"); code != 1 || !strings.Contains(h.stderr.String(), "'"+title+"'") || len(g.Log) != 0 {
		t.Fatalf("only another item: exit %d, requests %v, stderr %q", code, g.Log, h.stderr.String())
	}
	if code := h.itemKey("--auto-generate"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if len(op.Items) != 2 || op.Items[1].Title != title || len(g.Keys) != 1 || g.Keys[0].Key != op.Items[1].Public || publicOf(t, g.Secrets["RELEASE_DEPLOY_KEY"]) == other.Public {
		t.Errorf("items %d, keys %+v", len(op.Items), g.Keys)
	}
	assertKeptFromView(t, h, g, op)
}

// A key that was generated is reported although a later step fails, and the run that finishes the
// job is told to keep its flags.
func TestDeployKeyReportsTheGeneratedItemWhenALaterStepFails(t *testing.T) {
	for fail, want := range map[string]string{
		"POST /keys":        "with --replace and the same flags",
		"PUT /environments": "with --replace and the same flags",
		"DELETE /keys":      "holds the key in the 1Password item",
	} {
		h, g, op := itemHarness(t, "")
		g.AddKey("release")
		g.Fail = fail
		if code := h.itemKey("--replace", "--auto-generate"); code != 1 || !strings.Contains(h.stdout.String(), "1Password generated a key") {
			t.Errorf("%s: exit %d, stdout %q", fail, code, h.stdout.String())
		}
		if shown := h.stderr.String(); !strings.Contains(shown, want) || !strings.Contains(shown, "the same flags") || strings.Contains(shown, "new key") {
			t.Errorf("%s: stderr %q", fail, shown)
		}
		assertKeptFromView(t, h, g, op)
	}
}

// A key in use somewhere else is refused again however often the run is repeated.
func TestDeployKeyDoesNotSayToRetryAKeyInUseElsewhere(t *testing.T) {
	h, g, op := itemHarness(t, "")
	op.Add(testfake.NewSSHItem(itemName))
	g.Fail, g.FailStatus, g.FailMessage = "POST /keys", 422, "key is already in use"
	if code := h.itemKey(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	shown := h.stderr.String()
	if !strings.Contains(shown, "in use somewhere else") || strings.Contains(shown, "again") || strings.Contains(shown, "--replace") || strings.Contains(shown, "was not added") {
		t.Errorf("stderr %q", shown)
	}
	if len(g.Keys) != 0 || len(g.Secrets) != 0 {
		t.Errorf("changed: keys %+v", g.Keys)
	}
	assertKeptFromView(t, h, g, op)
}

func TestDeployKeyWithOtherAccessSaysToKeepTheFlags(t *testing.T) {
	h, g, op := itemHarness(t, "")
	item := testfake.NewSSHItem(itemName)
	op.Add(item)
	g.AddPublicKey("release", item.Public, false)
	if code := h.itemKey("--replace"); code != 1 || !strings.Contains(h.stderr.String(), "--replace and the same flags") || len(g.Log) != 0 {
		t.Errorf("exit %d, requests %v, stderr %q", code, g.Log, h.stderr.String())
	}
}

// The item is all that marks a key opted in by a flag alone.
func TestPlainReplaceDoesNotLeaveAnItemStale(t *testing.T) {
	for _, flags := range [][]string{{"--source", "1password", "--auto-generate"}, {"--auto-generate"}} {
		h, g, op := plainHarness(t, `"onePassword":{"vault":"Acme"}`)
		if code := h.itemKey(flags...); code != 0 {
			t.Fatalf("%v: exit %d, stderr %q", flags, code, h.stderr.String())
		}
		held := g.Secrets["RELEASE_DEPLOY_KEY"]
		g.Log = nil
		h.stderr.Reset()
		if code := h.itemKey("--replace"); code != 1 || !strings.Contains(h.stderr.String(), "leave it holding the old one") {
			t.Errorf("%v: exit %d, stderr %q", flags, code, h.stderr.String())
		}
		if len(g.Log) != 0 || g.Secrets["RELEASE_DEPLOY_KEY"] != held || len(op.Items) != 1 {
			t.Errorf("%v: changed %v", flags, g.Log)
		}
		assertKeptFromView(t, h, g, op)
	}
}

func TestPlainReplaceGoesAheadWithoutAnItem(t *testing.T) {
	for name, c := range map[string]struct {
		top, fail string
		unchecked bool
	}{
		"no item":            {`"onePassword":{"vault":"Acme"}`, "", false},
		"op cannot list":     {`"onePassword":{"vault":"Acme"}`, "item list", true},
		"no vault to ask in": {`"source":"prompt"`, "", false},
	} {
		h, g, op := plainHarness(t, c.top)
		op.Fail = c.fail
		if code := h.itemKey("--replace"); code != 0 || len(g.Keys) != 1 {
			t.Errorf("%s: exit %d, stderr %q", name, code, h.stderr.String())
		}
		if got := strings.Contains(h.stdout.String(), "was not checked"); got != c.unchecked {
			t.Errorf("%s: stdout %q", name, h.stdout.String())
		}
		if name == "no vault to ask in" && len(op.Calls) != 0 {
			t.Errorf("%s: calls %v", name, op.Calls)
		}
		assertKeptFromView(t, h, g, op)
	}
}

// Two items of the title are items all the same: the vault was read, so the run stops.
func TestPlainReplaceStopsAtTwoItemsOfTheTitle(t *testing.T) {
	h, g, op := plainHarness(t, `"onePassword":{"vault":"Acme"}`)
	for range 2 {
		op.Add(testfake.NewSSHItem("secretferry - acme/widgets/release"))
	}
	if code := h.itemKey("--replace"); code != 1 || !strings.Contains(h.stderr.String(), "more than one") {
		t.Errorf("exit %d, stderr %q", code, h.stderr.String())
	}
	if len(g.Log) != 0 || len(g.Keys) != 0 || len(g.Secrets) != 0 {
		t.Errorf("changed %v", g.Log)
	}
	assertKeptFromView(t, h, g, op)
}

func TestPlainReplaceEscapesTheTitleItPrints(t *testing.T) {
	h, _, op := plainHarness(t, `"onePassword":{"vault":"Acme","itemTitle":"\u001b {name}"}`)
	op.Fail = "item list"
	if code := h.itemKey("--replace"); code != 0 || strings.Contains(h.stdout.String(), "\x1b") {
		t.Errorf("exit %d, stdout %q", code, h.stdout.String())
	}
}
