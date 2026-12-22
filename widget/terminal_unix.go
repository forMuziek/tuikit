//go:build !windows

package widget

import (
	"os/exec"
	"syscall"
)

// ownSession makes the program the leader of a new session with the
// pseudo-terminal as its controlling terminal (xpty leaves that out), so job
// control works and Ctrl+C reaches what it runs.
func ownSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
}
