//go:build darwin || (linux && (386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x))

package tty

import (
	"os"
	"syscall"
	"unsafe"
)

// Discard throws away what was typed at terminal f and not read yet. Keys
// pressed while the turn ran were no answer to a question that was not
// there: an Enter too many would skip it, or a "1" take the first option.
// sudo and getpass do so before they ask for a password (tcsetattr with
// TCSAFLUSH).
func Discard(f *os.File) error { return discard(f.Fd()) }

// Foreground says whether kcodex is in the foreground of terminal f: what
// is typed there goes to it. Started with & it is not, and to read the
// terminal would stop it (SIGTTIN) until the user brings it back with fg:
// it would wait for them however long it was told to.
func Foreground(f *os.File) bool {
	var pgrp int32
	if err := ioctl(f.Fd(), syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&pgrp))); err != nil {
		return true
	}
	return int(pgrp) == syscall.Getpgrp()
}

// Width is how many columns terminal f has; 0: it is not known.
func Width(f *os.File) int {
	var size struct{ rows, cols, x, y uint16 }
	if err := ioctl(f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size))); err != nil {
		return 0
	}
	return int(size.cols)
}

func ioctl(fd uintptr, request, arg uintptr) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, arg); errno != 0 {
		return errno
	}
	return nil
}
