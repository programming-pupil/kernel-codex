//go:build !unix

package linetest

import "os/exec"

func inGroup(*exec.Cmd) {}
