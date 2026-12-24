package browser

import (
	"slices"
	"testing"
)

func TestEachSystemOpensTheWholeAddressWithoutAShell(t *testing.T) {
	const address = "https://github.com/settings/tokens/new?scopes=read:packages&description=packages"
	for goos, want := range map[string][]string{
		"linux":   {"xdg-open", address},
		"darwin":  {"open", address},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", address},
	} {
		name, args := command(goos, address)
		if got := append([]string{name}, args...); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

func TestAnOpenerThatCannotStartIsAnError(t *testing.T) {
	t.Setenv("PATH", "")
	if err := Open("https://example.com/"); err == nil {
		t.Error("no error with no opener to be found")
	}
}
