package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
	"github.com/tinkerbench-studio/secretferry/internal/update"
)

type upgradeHarness struct {
	*harness
	releases *testfake.Releases
	exe      string
}

// newUpgradeHarness is a release build at v1.0.0, at a terminal, with v2.0.0 released.
func newUpgradeHarness(t *testing.T, typed string) *upgradeHarness {
	t.Helper()
	h := newHarness(t, testfake.Options{})
	r := testfake.NewReleases("v2.0.0")
	t.Cleanup(r.Server.Close)
	r.Publish("v2.0.0", "linux", "amd64", "new program")
	exe := filepath.Join(t.TempDir(), "secretferry")
	if err := os.WriteFile(exe, []byte("old program"), 0o755); err != nil { //nolint:gosec // a stand-in for a program, which is executable
		t.Fatal(err)
	}
	cache := t.TempDir()
	h.env.Version = "v1.0.0"
	h.env.Stdin = strings.NewReader(typed)
	h.env.StdinIsTerminal = func() bool { return true }
	h.env.OutputIsTerminal = func() bool { return true }
	h.env.Update = &update.Client{
		BaseURL:    r.URL(),
		HTTP:       &http.Client{},
		GOOS:       "linux",
		GOARCH:     "amd64",
		CacheDir:   func() (string, error) { return cache, nil },
		Executable: func() (string, error) { return exe, nil },
		Now:        time.Now,
	}
	return &upgradeHarness{h, r, exe}
}

func (h *upgradeHarness) program() string {
	got, err := os.ReadFile(h.exe)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(got)
}

func (h *upgradeHarness) list() (stdout, stderr string, code int) {
	h.stdout.Reset()
	h.stderr.Reset()
	code = h.runPlain("list", "--config", example)
	return h.stdout.String(), h.stderr.String(), code
}

const offer = "secretferry v2.0.0 is available (you have v1.0.0). Upgrade now? [y/N] "

func TestACommandOffersTheNewVersionAndUpgradesOnYes(t *testing.T) {
	for _, typed := range []string{"y\n", "YES\r\n"} {
		h := newUpgradeHarness(t, typed)
		_, stderr, code := h.list()
		if code != 0 || !strings.Contains(stderr, offer) || !strings.Contains(stderr, "Upgraded ") {
			t.Fatalf("%q: exit %d, stderr %q", typed, code, stderr)
		}
		if h.program() != "new program" {
			t.Errorf("%q: the program is %q", typed, h.program())
		}
	}
}

func TestVersionOffersTheNewVersionToo(t *testing.T) {
	h := newUpgradeHarness(t, "y\n")
	if code := h.runPlain("version"); code != 0 || h.stdout.String() != "secretferry v1.0.0\n" || h.program() != "new program" {
		t.Errorf("exit %d, stdout %q, program %q", code, h.stdout.String(), h.program())
	}
}

func TestAnythingButYesDoesNotUpgrade(t *testing.T) {
	for _, typed := range []string{"\n", "n\n", "yess\n", "", "y"} {
		h := newUpgradeHarness(t, typed)
		_, stderr, code := h.list()
		// A "y" ended by end of input is still an answer.
		want := "old program"
		if typed == "y" {
			want = "new program"
		}
		if code != 0 || !strings.Contains(stderr, offer) || h.program() != want {
			t.Errorf("%q: exit %d, stderr %q, program %q", typed, code, stderr, h.program())
		}
	}
}

func TestTheQuestionTakesOnlyItsOwnLine(t *testing.T) {
	h := newUpgradeHarness(t, "n\nnext command\n")
	h.list()
	if rest, _ := io.ReadAll(h.env.Stdin); string(rest) != "next command\n" {
		t.Errorf("left %q", rest)
	}
}

func TestADeclinedUpgradeIsNotAskedAgainThatDay(t *testing.T) {
	h := newUpgradeHarness(t, "n\ny\n")
	h.list()
	_, stderr, _ := h.list()
	if strings.Contains(stderr, "available") || len(h.releases.Requests()) != 1 {
		t.Errorf("stderr %q, requests %v", stderr, h.releases.Requests())
	}
}

func TestNoCheckIsMadeWhereItShouldNotBe(t *testing.T) {
	for name, set := range map[string]func(h *upgradeHarness){
		"input is not a terminal":  func(h *upgradeHarness) { h.env.StdinIsTerminal = func() bool { return false } },
		"output is not a terminal": func(h *upgradeHarness) { h.env.OutputIsTerminal = func() bool { return false } },
		"turned off":               func(h *upgradeHarness) { h.envVars[noUpdateCheck] = "1" },
		"a local build":            func(h *upgradeHarness) { h.env.Version = "dev" },
	} {
		h := newUpgradeHarness(t, "y\n")
		set(h)
		_, stderr, code := h.list()
		if code != 0 || stderr != "" || len(h.releases.Requests()) != 0 || h.program() != "old program" {
			t.Errorf("%s: exit %d, stderr %q, requests %v", name, code, stderr, h.releases.Requests())
		}
	}
}

func TestHelpConfigAndFailedCommandsMakeNoCheck(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"--help"}, 0},
		{[]string{"list", "--help"}, 0},
		{[]string{"upgrade", "--help"}, 0},
		{[]string{"version", "--help"}, 0},
		{[]string{"config", "validate", "--config", example}, 0},
		{[]string{"list", "--config", "no-such-file.json"}, 1},
	} {
		h := newUpgradeHarness(t, "y\n")
		if code := h.runPlain(c.args...); code != c.code || len(h.releases.Requests()) != 0 {
			t.Errorf("%v: exit %d, requests %v", c.args, code, h.releases.Requests())
		}
	}
}

func TestALookupThatFailsChangesNothingAboutTheCommand(t *testing.T) {
	plain := newUpgradeHarness(t, "")
	plain.env.Update = nil
	wantOut, wantErr, wantCode := plain.list()

	for name, spoil := range map[string]func(h *upgradeHarness){
		"the releases page is unreachable": func(h *upgradeHarness) { h.releases.Server.Close() },
		"the latest release is nonsense":   func(h *upgradeHarness) { h.releases.Latest = "soon" },
		"the latest release is this one":   func(h *upgradeHarness) { h.releases.Latest = "v1.0.0" },
	} {
		h := newUpgradeHarness(t, "y\n")
		spoil(h)
		out, stderr, code := h.list()
		if out != wantOut || stderr != wantErr || code != wantCode || h.program() != "old program" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out, stderr)
		}
	}
}

func TestAFailedUpgradeLeavesTheCommandSucceeded(t *testing.T) {
	h := newUpgradeHarness(t, "y\n")
	delete(h.releases.Files, "v2.0.0/checksums.txt")
	_, stderr, code := h.list()
	if code != 0 || !strings.Contains(stderr, "Could not download checksums.txt") || h.program() != "old program" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestUpgradeCommand(t *testing.T) {
	// It asks even when the automatic check was made today or is turned off.
	h := newUpgradeHarness(t, "n\ny\n")
	h.envVars[noUpdateCheck] = "1"
	if code := h.runPlain("upgrade"); code != 0 || !strings.Contains(h.stderr.String(), offer) || h.program() != "old program" {
		t.Fatalf("declined: exit %d, stderr %q", code, h.stderr.String())
	}
	if code := h.runPlain("upgrade"); code != 0 || h.program() != "new program" {
		t.Errorf("accepted: exit %d, stderr %q", code, h.stderr.String())
	}
}

func TestUpgradeCommandSaysWhyItDidNot(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		set  func(h *upgradeHarness)
		code int
		says string
	}{
		"up to date":     {nil, func(h *upgradeHarness) { h.releases.Latest = "v1.0.0" }, 0, "v1.0.0 is up to date"},
		"lookup failed":  {nil, func(h *upgradeHarness) { h.releases.Server.Close() }, 1, "Could not find out"},
		"no terminal":    {nil, func(h *upgradeHarness) { h.env.StdinIsTerminal = nil }, 1, "v2.0.0 is available"},
		"a local build":  {nil, func(h *upgradeHarness) { h.env.Version = "dev" }, 1, "no release version"},
		"a failed check": {nil, func(h *upgradeHarness) { delete(h.releases.Files, "v2.0.0/checksums.txt") }, 1, "checksums.txt"},
		"a stray word":   {[]string{"WORD-THAT-MIGHT-BE-THE-VALUE"}, func(*upgradeHarness) {}, 1, "takes no options"},
	} {
		h := newUpgradeHarness(t, "y\n")
		c.set(h)
		code := h.runPlain(append([]string{"upgrade"}, c.args...)...)
		all := h.stdout.String() + h.stderr.String()
		if code != c.code || !strings.Contains(all, c.says) || h.program() != "old program" {
			t.Errorf("%s: exit %d, output %q", name, code, all)
		}
		if strings.Contains(all, "WORD-THAT") {
			t.Errorf("%s: quoted the word", name)
		}
	}
}

// interruptAt is a stderr that interrupts the process once it has been asked the
// question, and an input that is never answered.
type interruptAt struct {
	io.Writer
	t *testing.T
}

func (w interruptAt) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "[y/N]") {
		self, err := os.FindProcess(os.Getpid())
		if err == nil {
			err = self.Signal(os.Interrupt)
		}
		if err != nil {
			w.t.Skip("cannot interrupt here")
		}
	}
	return w.Writer.Write(p)
}

func TestCtrlCAtTheQuestionLeavesTheCommandSucceeded(t *testing.T) {
	h := newUpgradeHarness(t, "")
	in, typing := io.Pipe()
	defer func() { _ = typing.Close() }()
	h.env.Stdin = in
	h.env.Stderr = interruptAt{&h.stderr, t}
	_, stderr, code := h.list()
	if code != 0 || !strings.Contains(stderr, "Not upgraded") || h.program() != "old program" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}
