//go:build unix

package browser

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Open is run against a handler that writes down what it was started with and then stays, so its
// process group can be asked for.
func TestOpenKeepsCredentialsAndTerminalSignalsFromTheHandler(t *testing.T) {
	const address = "https://example.com/new"
	t.Setenv("DISPLAY", ":0")
	for _, name := range []string{"CLOUDFLARE_API_TOKEN", "CF_API_TOKEN", "CF_API_KEY", "CLOUDFLARE_API_KEY", "GH_TOKEN", "GITHUB_TOKEN", "OP_SESSION_example"} {
		t.Setenv(name, "not-a-real-token")
	}
	program, _, err := command(runtime.GOOS, os.Getenv, address)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	started := filepath.Join(dir, "started")
	script := "#!/bin/sh\n{ echo $$; /usr/bin/env; } > '" + started + ".part' && /bin/mv '" + started + ".part' '" + started + "'\nexec /bin/sleep 60\n"
	if err := os.WriteFile(filepath.Join(dir, program), []byte(script), 0o700); err != nil { //nolint:gosec // it has to be run
		t.Fatal(err)
	}
	if err := Open(address); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got, err = os.ReadFile(started); err == nil { //nolint:gosec // a file of this test's own
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the handler was not run")
		}
	}
	first, environ, _ := strings.Cut(string(got), "\n")
	pid, err := strconv.Atoi(first)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	if group, err := syscall.Getpgid(pid); err != nil || group != pid {
		t.Errorf("the handler %d is in process group %d, %v; want one of its own", pid, group, err)
	}
	if !strings.Contains(environ, "DISPLAY=:0\n") {
		t.Error("the handler was not given DISPLAY")
	}
	if strings.Contains(environ, "not-a-real-token") {
		t.Error("the handler was given a credential")
	}
}
