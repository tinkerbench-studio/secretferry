// Package browser opens a web page in the person's browser.
package browser

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

var errNoDesktop = errors.New("there is no desktop to open a browser on")

// Open starts the system's handler for address and does not wait for it: some handlers stay
// running for as long as the browser does. The handler is not given the run's credentials, and on
// Unix it has a process group of its own, so Ctrl-C at the terminal does not reach it.
func Open(address string) error {
	name, args, err := command(runtime.GOOS, os.Getenv, address)
	if err != nil {
		return err
	}
	cmd := exec.Command(name, args...) //nolint:gosec // a fixed program per system, the address one argument of it and no shell
	cmd.Env = withoutCredentials(os.Environ())
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// withoutCredentials is environ less the Cloudflare and GitHub credentials and the variables that
// sign op in. A browser started here may keep running long after the run, and needs none of them.
func withoutCredentials(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		name = strings.ToUpper(name) // Windows takes a name in any case
		switch name {
		case "CLOUDFLARE_API_TOKEN", "CF_API_TOKEN", "CF_API_KEY", "CLOUDFLARE_API_KEY", "GH_TOKEN", "GITHUB_TOKEN", "OP_SERVICE_ACCOUNT_TOKEN", "OP_CONNECT_TOKEN":
			return true
		}
		return strings.HasPrefix(name, "OP_SESSION")
	})
}

// command is what opens address on the system goos. On systems other than macOS and Windows a
// desktop is needed: without one xdg-open may start a text browser, which would read the terminal
// the value is about to be typed into.
func command(goos string, getenv func(string) string, address string) (name string, args []string, err error) {
	switch goos {
	case "darwin":
		return "open", []string{address}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", address}, nil
	}
	if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return "", nil, errNoDesktop
	}
	return "xdg-open", []string{address}, nil
}
