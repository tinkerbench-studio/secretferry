package browser

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestCommandPassesTheAddressAsOneArgument(t *testing.T) {
	const address = "https://example.com/new?a=1&b=$(x)"
	desktop := func(k string) string { return map[string]string{"DISPLAY": ":0"}[k] }
	wayland := func(k string) string { return map[string]string{"WAYLAND_DISPLAY": "wayland-0"}[k] }
	none := func(string) string { return "" }
	for name, c := range map[string]struct {
		goos   string
		getenv func(string) string
		want   []string
	}{
		"mac":     {"darwin", none, []string{"open", address}},
		"windows": {"windows", none, []string{"rundll32", "url.dll,FileProtocolHandler", address}},
		"x11":     {"linux", desktop, []string{"xdg-open", address}},
		"wayland": {"linux", wayland, []string{"xdg-open", address}},
	} {
		t.Run(name, func(t *testing.T) {
			program, args, err := command(c.goos, c.getenv, address)
			if err != nil || !slices.Equal(append([]string{program}, args...), c.want) {
				t.Errorf("command = %q %q, %v; want %q", program, args, err, c.want)
			}
		})
	}
	if program, _, err := command("linux", none, address); err == nil {
		t.Errorf("with no desktop it would run %q", program)
	}
}

// Open is run against a stand-in for the system's handler, found on PATH, so no browser starts.
func TestOpenRunsTheSystemsHandler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	const address = "https://example.com/new?a=1&b=2"
	t.Setenv("DISPLAY", ":0")
	program, _, err := command(runtime.GOOS, os.Getenv, address)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := Open(address); err == nil {
		t.Error("no error with no handler to start")
	}

	// Written beside and renamed, so the file is whole once it is there.
	opened := filepath.Join(dir, "opened")
	script := "#!/bin/sh\nprintf %s \"$1\" > '" + opened + ".part' && /bin/mv '" + opened + ".part' '" + opened + "'\n"
	if err := os.WriteFile(filepath.Join(dir, program), []byte(script), 0o700); err != nil { //nolint:gosec // it has to be run
		t.Fatal(err)
	}
	if err := Open(address); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got, err := os.ReadFile(opened) //nolint:gosec // a file of this test's own
		if err == nil {
			if string(got) != address {
				t.Errorf("the handler was given %q", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the handler was not run")
		}
	}
}

func TestWithoutCredentialsDropsOnlyTheCredentials(t *testing.T) {
	kept := []string{"PATH=/bin", "DISPLAY=:0", "GH_TOKEN_FILE=x", "OP_CONNECT_HOST=h", "NOTE=GH_TOKEN=x", "=C:=C:\\"}
	dropped := []string{
		"CLOUDFLARE_API_TOKEN=x", "CF_API_TOKEN=x", "CF_API_KEY=x", "CLOUDFLARE_API_KEY=x", "GH_TOKEN=x", "GITHUB_TOKEN=x", "Github_Token=x",
		"OP_SERVICE_ACCOUNT_TOKEN=x", "OP_CONNECT_TOKEN=x", "OP_SESSION=x", "OP_SESSION_my=x",
	}
	if got := withoutCredentials(append(slices.Clone(dropped), kept...)); !slices.Equal(got, kept) {
		t.Errorf("withoutCredentials = %q; want %q", got, kept)
	}
}
