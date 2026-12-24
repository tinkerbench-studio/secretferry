// Package browser opens an address in the person's web browser.
package browser

import (
	"os/exec"
	"runtime"
)

// Open starts the system's opener on the address. It does not wait for the browser: an error
// means only that the opener could not be started, so the caller still shows the address.
func Open(address string) error {
	name, args := command(runtime.GOOS, address)
	cmd := exec.Command(name, args...) //nolint:gosec // a fixed program, given an address built from validated configuration, and no shell
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// command is the opener of an operating system. None of them goes through a shell, which
// would read the & in an address.
func command(goos, address string) (string, []string) {
	switch goos {
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", address}
	case "darwin":
		return "open", []string{address}
	default:
		return "xdg-open", []string{address}
	}
}
