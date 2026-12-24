package unifiedexec

import (
	"bytes"
	"syscall"
	"unsafe"
)

// slaveName readies the slave of master to be opened, and returns its
// name, /dev/ttysNNN: what grantpt, unlockpt and ptsname do in the C
// library.
func slaveName(master uintptr) (string, error) {
	if err := ioctl(master, syscall.TIOCPTYGRANT, 0); err != nil {
		return "", err
	}
	if err := ioctl(master, syscall.TIOCPTYUNLK, 0); err != nil {
		return "", err
	}
	var name [128]byte // the size is part of the request's number
	if err := ioctl(master, syscall.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); err != nil {
		return "", err
	}
	s, _, _ := bytes.Cut(name[:], []byte{0})
	return string(s), nil
}
