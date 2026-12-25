//go:build unix

package codemode

import "syscall"

// running says whether the process pid is there. One of this program's own
// that has ended, and was not waited for, is.
func running(pid int) bool { return syscall.Kill(pid, 0) == nil }
