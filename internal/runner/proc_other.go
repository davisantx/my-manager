//go:build !linux

package runner

import "syscall"

// panelSysProcAttr isolates panel commands in their own process group so
// SIGTERM/SIGKILL targets the command and all of its children together.
func panelSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Setpgid: true,
	}
}
