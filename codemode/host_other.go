//go:build !unix

package codemode

import "os/exec"

// apart is nothing here.
func apart(*exec.Cmd) {}
