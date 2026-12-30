package app

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

const vendorMissing = "1Password has no item '" + vendorItem + "' in the Acme vault."

// personAt is a harness whose standard input is a person, who answers the prompt with answer.
func personAt(t *testing.T, answer string) *harness {
	t.Helper()
	h := newHarness(t, testfake.Options{})
	h.env.StdinIsTerminal = func() bool { return true }
	h.answer = answer
	return h
}

func (h *harness) setVendor() int {
	h.t.Helper()
	return h.run("set", "--name", vendorKey, "--source", "1password")
}

func (h *harness) rotateVendor() int {
	h.t.Helper()
	return h.run("rotate", "--name", vendorKey, "--confirm", vendorKey, "--source", "1password")
}

// nothingMade fails if an item was saved or the target written to.
func (h *harness) nothingMade() {
	h.t.Helper()
	if h.firstCreate() != -1 || h.posts() != 0 {
		h.t.Errorf("an item was saved (%v) or the target written to (%d)", h.firstCreate() != -1, h.posts())
	}
}

func (h *harness) assertStderr(want string) {
	h.t.Helper()
	if !strings.Contains(h.stderr.String(), want) {
		h.t.Errorf("stderr lacks %q:\n%s", want, h.stderr.String())
	}
}

func TestSetOffersToMakeAMissingItemAndReadsItBackBeforeWriting(t *testing.T) {
	h := personAt(t, vendorValue+"\n")
	var opCallsAtWrite []string
	h.env.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			for _, args := range h.opCalls {
				opCallsAtWrite = append(opCallsAtWrite, args[1])
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	if code := h.setVendor(); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	// Looked for, listed, saved and read back, all before the target is written to.
	if want := []string{"get", "list", "list", "create", "get"}; !slices.Equal(opCallsAtWrite, want) {
		t.Errorf("op calls before the write = %v, want %v", opCallsAtWrite, want)
	}
	stored, ok := h.api.Inspect(vendorKey)
	if !ok || stored.Value != vendorValue || h.items[vendorItem] != vendorValue {
		t.Errorf("stored %+v, %v; 1Password holds %q", stored, ok, h.items[vendorItem])
	}
	if h.asked != 1 || !strings.Contains(h.lastPrompt, vendorMissing) || !strings.Contains(h.lastPrompt, "save as that item") {
		t.Errorf("asked %d times: %q", h.asked, h.lastPrompt)
	}
	for _, want := range []string{"Saved the value as '" + vendorItem + "' in the Acme vault, then read it back.", "Set " + vendorKey + ".", "that 1Password item is the copy"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, h.stdout.String())
		}
	}
	h.assertNeverShown(vendorValue)
}

func TestRotateOffersToMakeAMissingItem(t *testing.T) {
	h := personAt(t, vendorValue)
	h.api.Seed(vendorKey, "old")
	if code := h.rotateVendor(); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if stored, _ := h.api.Inspect(vendorKey); stored.Value != vendorValue || h.items[vendorItem] != vendorValue {
		t.Errorf("stored %q, 1Password %q", stored.Value, h.items[vendorItem])
	}
	if !strings.Contains(h.stdout.String(), "Saved the value as") {
		t.Errorf("stdout = %q", h.stdout.String())
	}
	h.assertNeverShown(vendorValue)
}

func TestRotateUsesAnItemThatIsThereAndNeverChangesIt(t *testing.T) {
	h := personAt(t, "typed-and-not-wanted")
	h.api.Seed(vendorKey, "old")
	h.items[vendorItem] = vendorValue
	if code := h.rotateVendor(); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if stored, _ := h.api.Inspect(vendorKey); stored.Value != vendorValue {
		t.Errorf("stored %q", stored.Value)
	}
	if h.asked != 0 || h.firstCreate() != -1 || h.items[vendorItem] != vendorValue {
		t.Errorf("asked %d, created %v, item %q", h.asked, h.firstCreate() != -1, h.items[vendorItem])
	}
}

func TestAMissingItemFailsAsBeforeWithoutATerminal(t *testing.T) {
	for label, terminal := range map[string]func() bool{"not a terminal": func() bool { return false }, "unknown": nil} {
		t.Run(label, func(t *testing.T) {
			h := personAt(t, vendorValue)
			h.env.StdinIsTerminal = terminal
			if code := h.setVendor(); code != 1 {
				t.Fatalf("exit %d", code)
			}
			h.assertStderr(vendorMissing)
			if h.asked != 0 {
				t.Errorf("asked %d times", h.asked)
			}
			h.nothingMade()
		})
	}
}

// Each of these stops before anything is saved or written.
func TestNoItemIsMadeWhen(t *testing.T) {
	for name, c := range map[string]struct {
		answer  string
		arrange func(h *harness)
		asked   int
		want    string
	}{
		"the answer is blank": {
			answer: "  ", asked: 1, want: "No value was given, so nothing was saved.",
		},
		"the value breaks the secret's rule": {
			answer: "has a space", asked: 1, want: "printable characters",
		},
		"op is not signed in": {
			answer: vendorValue, arrange: func(h *harness) { h.opSignedOut = true }, want: "could not list the items in the Acme vault: `op` is not signed in",
		},
		"the item is there but cannot be read": {
			answer: vendorValue, arrange: func(h *harness) { h.items[vendorItem] = "x"; h.opUnreadable = true }, want: "could not read its password",
		},
		"the CLI is not installed": {
			answer: vendorValue, arrange: func(h *harness) { h.opNotInstall = true }, want: "is not installed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := personAt(t, c.answer)
			if c.arrange != nil {
				c.arrange(h)
			}
			if code := h.setVendor(); code != 1 {
				t.Fatalf("exit %d", code)
			}
			h.assertStderr(c.want)
			if h.asked != c.asked {
				t.Errorf("asked %d times, want %d", h.asked, c.asked)
			}
			h.nothingMade()
			h.assertNeverShown(strings.TrimSpace(c.answer))
		})
	}
}

func TestASecretWithAGenerateFormIsNotAskedFor(t *testing.T) {
	h := personAt(t, signingValue)
	if code := h.run("set", "--name", signingA, "--source", "1password"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	h.assertStderr("1Password has no item '" + signingItem + "'")
	if h.asked != 0 {
		t.Errorf("asked %d times", h.asked)
	}
	h.nothingMade()
}

func TestNothingIsWrittenWhenTheItemCannotBeSavedOrReadBack(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(h *harness)
		want    string
	}{
		"the save fails":            {func(h *harness) { h.opNoCreate = true }, "could not save the item"},
		"the copy reads back wrong": {func(h *harness) { h.breakReadback = true }, "The 1Password copy does not match"},
	} {
		t.Run(name, func(t *testing.T) {
			h := personAt(t, vendorValue)
			c.arrange(h)
			if code := h.setVendor(); code != 1 {
				t.Fatalf("exit %d", code)
			}
			h.assertStderr(c.want)
			if h.posts() != 0 {
				t.Errorf("the target was written to")
			}
			h.assertNeverShown(vendorValue)
		})
	}
}

func TestAFailedWriteSaysTheItemWasSaved(t *testing.T) {
	for name, command := range map[string]func(h *harness) int{"set": (*harness).setVendor, "rotate": (*harness).rotateVendor} {
		t.Run(name, func(t *testing.T) {
			h := personAt(t, vendorValue)
			if name == "rotate" {
				h.api.Seed(vendorKey, "old")
			}
			h.env.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet {
					return nil, errors.New("no connection")
				}
				return http.DefaultTransport.RoundTrip(r)
			})}
			if code := command(h); code != 1 {
				t.Fatalf("exit %d", code)
			}
			if !strings.Contains(h.stdout.String(), "The item is still there, and running this again uses it.") {
				t.Errorf("stdout = %q", h.stdout.String())
			}
			h.assertNeverShown(vendorValue)
		})
	}
}

// The item can turn up while the prompt is open: another run, or the person saving it by hand.
func TestNoSecondItemIsMadeWhenOneAppearsDuringThePrompt(t *testing.T) {
	for name, command := range map[string]func(h *harness) int{"set": (*harness).setVendor, "rotate": (*harness).rotateVendor} {
		t.Run(name, func(t *testing.T) {
			h := personAt(t, vendorValue)
			if name == "rotate" {
				h.api.Seed(vendorKey, "old")
			}
			h.env.ReadValue = func(string) (string, error) {
				h.items[vendorItem] = "saved-by-someone-else"
				return vendorValue, nil
			}
			if code := command(h); code != 1 {
				t.Fatalf("exit %d", code)
			}
			h.assertStderr("added while the value was asked for, so nothing was saved")
			h.nothingMade()
			if h.items[vendorItem] != "saved-by-someone-else" {
				t.Errorf("the item was changed")
			}
			h.assertNeverShown(vendorValue)
		})
	}
}

// The commands that make a value look the same way before they save one.
func TestNoValueIsMadeForAnItemThatCannotBeLookedForOrRead(t *testing.T) {
	for command, args := range map[string][]string{
		"provision":           {"provision", "--name", signingA},
		"set --auto-generate": {"set", "--name", signingA, "--auto-generate"},
	} {
		for name, c := range map[string]struct {
			arrange func(h *harness)
			want    string
		}{
			"cannot be read":   {func(h *harness) { h.items[signingItem] = signingValue; h.opUnreadable = true }, "could not read its password"},
			"cannot be listed": {func(h *harness) { h.opSignedOut = true }, "could not list the items in the Acme vault"},
		} {
			t.Run(command+"/"+name, func(t *testing.T) {
				h := newHarness(t, testfake.Options{})
				c.arrange(h)
				if code := h.run(args...); code != 1 {
					t.Fatalf("exit %d", code)
				}
				h.assertStderr(c.want)
				h.nothingMade()
			})
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
