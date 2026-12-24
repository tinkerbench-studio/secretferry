// Package browser opens a web page in the person's browser.
package browser

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

var errNoDesktop = errors.New("there is no desktop to open a browser on")

// Open starts the system's handler for address and does not wait for it: some handlers stay
// running for as long as the browser does.
func Open(address string) error {
	name, args, err := command(runtime.GOOS, os.Getenv, address)
	if err != nil {
		return err
	}
	cmd := exec.Command(name, args...) //nolint:gosec // a fixed program per system, the address one argument of it and no shell
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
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
