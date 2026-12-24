//go:build 386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x

package tty

// discard is tcflush(fd, TCIFLUSH), as the C library does it. Package
// syscall has no name for the request; the number is the same on all the
// architectures named above, not on mips or ppc64.
func discard(fd uintptr) error {
	const tcflsh, tciflush = 0x540b, 0
	return ioctl(fd, tcflsh, tciflush)
}
