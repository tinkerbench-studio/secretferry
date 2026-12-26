package app

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/tinkerbench-studio/secretferry/internal/browser"
	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

const makePage = "https://github.com/settings/tokens/new?scopes=read:packages&description=acme-packages-token"

const pageEntry = `{"kind": "packages-token", "name": "acme-packages-token", "createUrl": "` + makePage + `",
	"target": {"type": "github", "repository": "acme/widgets", "store": "dependabot", "secret": "PACKAGES_TOKEN"}}`

const pageConfiguration = `{"onePassword": {"vault": "Acme"}, "secrets": [` + pageEntry + `]}`

// atATerminal makes standard input a person and records, in order, what was opened and asked.
func atATerminal(h *harness, openError error) *[]string {
	events := &[]string{}
	h.env.StdinIsTerminal = func() bool { return true }
	h.env.OpenURL = func(address string) error {
		if !strings.Contains(h.stderr.String(), address) {
			h.t.Errorf("opened before the address was printed")
		}
		*events = append(*events, "open "+address)
		return openError
	}
	read := h.env.ReadValue
	h.env.ReadValue = func(p string) (string, error) {
		*events = append(*events, "ask")
		return read(p)
	}
	return events
}

func TestAPromptOnATerminalPrintsAndOpensTheCreateURL(t *testing.T) {
	for name, args := range map[string][]string{
		"set":               {"set", "--name", depName},
		"set auto-generate": {"set", "--name", depName, "--auto-generate"},
		"rotate":            {"rotate", "--name", depName, "--confirm", depName},
	} {
		t.Run(name, func(t *testing.T) {
			h, g := targetHarness(t, pageConfiguration)
			if args[0] == "rotate" {
				g.Dependabot[depSecret] = "old"
			}
			h.answer = ghValue
			events := atATerminal(h, nil)
			h.ok(args...)
			want := "open " + makePage + "|ask"
			if got := strings.Join(*events, "|"); got != want {
				t.Errorf("events = %q, want %q", got, want)
			}
			if !strings.Contains(h.stderr.String(), "Make the value here: "+makePage+"\n") {
				t.Errorf("stderr %q", h.stderr.String())
			}
		})
	}
}

// The docs say so: the page opens before the person can answer, so also for a value then made.
func TestAutoGenerateOpensTheCreateURLBeforeABlankAnswerMakesTheValue(t *testing.T) {
	h, g := targetHarness(t, strings.Replace(pageConfiguration, `"createUrl"`, `"generate": "base64-32", "createUrl"`, 1))
	h.answer = ""
	events := atATerminal(h, nil)
	h.ok("set", "--name", depName, "--auto-generate")
	if got, want := strings.Join(*events, "|"), "open "+makePage+"|ask"; got != want {
		t.Errorf("events = %q, want %q", got, want)
	}
	made := h.items["secretferry - "+depName]
	if made == "" || g.Dependabot[depSecret] != made {
		t.Errorf("made a value %t, wrote the same one %t", made != "", g.Dependabot[depSecret] == made)
	}
}

func TestABrowserThatDoesNotOpenDoesNotStopTheRun(t *testing.T) {
	h, g := targetHarness(t, pageConfiguration)
	h.answer = ghValue
	events := atATerminal(h, errors.New("no browser"))
	h.ok("set", "--name", depName)
	if len(*events) != 2 || g.Dependabot[depSecret] == "" {
		t.Errorf("events %q, written %t", *events, g.Dependabot[depSecret] != "")
	}
	if !strings.Contains(h.stderr.String(), "Could not open a browser") {
		t.Errorf("stderr %q", h.stderr.String())
	}
}

func TestNoBrowserIsOpenedWithoutAPromptOnATerminal(t *testing.T) {
	noPage := strings.Replace(pageConfiguration, `"createUrl": "`+makePage+`",`, "", 1)
	for name, c := range map[string]struct {
		configuration string
		terminal      bool
		args          []string
	}{
		"piped standard input": {pageConfiguration, false, []string{"set", "--name", depName}},
		"--source stdin":       {pageConfiguration, true, []string{"set", "--name", depName, "--source", "stdin"}},
		"--source 1password":   {pageConfiguration, true, []string{"set", "--name", depName, "--source", "1password"}},
		"provision": {strings.Replace(pageConfiguration, `"createUrl"`, `"generate": "base64-32", "createUrl"`, 1),
			true, []string{"provision", "--name", depName}},
		"no createUrl": {noPage, true, []string{"set", "--name", depName}},
	} {
		t.Run(name, func(t *testing.T) {
			h, g := targetHarness(t, c.configuration)
			h.answer = ghValue
			h.env.Stdin = strings.NewReader(ghValue)
			h.items["secretferry - "+depName] = ghValue
			events := atATerminal(h, nil)
			h.env.StdinIsTerminal = func() bool { return c.terminal }
			h.ok(c.args...)
			if g.Dependabot[depSecret] == "" {
				t.Fatal("the secret was not written, so the case proves nothing")
			}
			for _, event := range *events {
				if strings.HasPrefix(event, "open ") {
					t.Errorf("events = %q", *events)
				}
			}
			if strings.Contains(h.stderr.String(), "Make the value here") {
				t.Errorf("stderr %q", h.stderr.String())
			}
		})
	}
}

func TestAddSecretKeepsACreateURL(t *testing.T) {
	h, _ := targetHarness(t, pageConfiguration)
	h.ok("config", "add-secret", "--kind", "other", "--template", "acme-other")
	text, err := os.ReadFile(h.config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), `"createUrl": "`+makePage+`"`) {
		t.Errorf("the file is %s", text)
	}
}

func TestValidateRefusesABadCreateURLAndWritesNothing(t *testing.T) {
	configuration := strings.Replace(pageConfiguration, "https://", "http://", 1)
	h, _ := targetHarness(t, configuration)
	h.api = testfake.New(testfake.Options{})
	t.Cleanup(h.api.Server.Close)
	h.refused([]string{`secret "packages-token": createUrl must be an https address`}, "config", "validate")
	if h.stdout.Len() != 0 {
		t.Errorf("stdout %q", h.stdout.String())
	}
}

// Every other test here brings its own opener, so this holds the real binary to the real one. It
// compares the functions without calling it.
func TestTheRealProcessOpensTheBrowser(t *testing.T) {
	got := reflect.ValueOf(DefaultEnv("test").OpenURL).Pointer()
	if got != reflect.ValueOf(browser.Open).Pointer() {
		t.Error("DefaultEnv does not open a createUrl with browser.Open")
	}
}

func TestAPromptOnATerminalOpensThePageBuiltFromTheTargetScopes(t *testing.T) {
	scoped := strings.Replace(pageConfiguration, `"createUrl": "`+makePage+`",`, "", 1)
	scoped = strings.Replace(scoped, `"store"`, `"scopes": ["read:packages"], "store"`, 1)
	page := "https://github.com/settings/tokens/new?scopes=read:packages&description=" + depName
	for name, args := range map[string][]string{
		"set":    {"set", "--name", depName},
		"rotate": {"rotate", "--name", depName, "--confirm", depName},
	} {
		t.Run(name, func(t *testing.T) {
			h, g := targetHarness(t, scoped)
			if args[0] == "rotate" {
				g.Dependabot[depSecret] = "old"
			}
			h.answer = ghValue
			events := atATerminal(h, nil)
			h.ok(args...)
			if got, want := strings.Join(*events, "|"), "open "+page+"|ask"; got != want {
				t.Errorf("events = %q, want %q", got, want)
			}
		})
	}
}
