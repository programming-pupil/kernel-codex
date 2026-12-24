package unifiedexec

import (
	"strconv"
	"syscall"
	"unsafe"
)

// slaveName unlocks the slave of master, and returns its name,
// /dev/pts/N: what unlockpt and ptsname do in the C library.
func slaveName(master uintptr) (string, error) {
	var locked int32 // 0: unlock it
	if err := ioctl(master, syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&locked))); err != nil {
		return "", err
	}
	var n uint32
	if err := ioctl(master, syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); err != nil {
		return "", err
	}
	return "/dev/pts/" + strconv.Itoa(int(n)), nil
}
