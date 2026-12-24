//go:build !unix

package browser

import "os/exec"

// ownProcessGroup does nothing where there is no Unix process group.
func ownProcessGroup(*exec.Cmd) {}
