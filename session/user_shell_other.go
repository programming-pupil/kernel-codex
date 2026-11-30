//go:build !unix

package session

import "os/exec"

// killGroup does nothing here: no process groups. When the context ends,
// exec kills the shell alone, and WaitDelay keeps Wait from waiting on
// what the shell started.
func killGroup(*exec.Cmd) {}
