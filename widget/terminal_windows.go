package widget

import "os/exec"

// ownSession: ConPTY gives the program its console itself.
func ownSession(*exec.Cmd) {}
