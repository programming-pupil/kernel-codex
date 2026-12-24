package tty

import (
	"syscall"
	"unsafe"
)

// discard is tcflush(fd, TCIFLUSH), as the C library does it.
func discard(fd uintptr) error {
	what := int32(1) // FREAD: the input
	return ioctl(fd, syscall.TIOCFLUSH, uintptr(unsafe.Pointer(&what)))
}
