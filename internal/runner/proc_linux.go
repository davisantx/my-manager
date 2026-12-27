//go:build linux

package runner

import "syscall"

// panelSysProcAttr configures a dedicated process group and kernel Pdeathsig so
// panel commands are terminated automatically even if my-manager crashes or receives SIGKILL.
// Callers MUST invoke cmd.Start() and cmd.Wait() on the same runtime.LockOSThread() goroutine
// so Pdeathsig does not fire prematurely when Go recycles worker threads.
func panelSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGKILL,
	}
}
