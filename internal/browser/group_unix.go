//go:build unix

package browser

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup keeps the terminal's signals from cmd: xdg-open may run the browser as its own
// child, which Ctrl-C at a prompt would otherwise close.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
