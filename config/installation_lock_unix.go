//go:build unix

package config

import (
	"os"
	"syscall"
)

// lockFile takes a lock on f, shared or exclusive, waiting for it: flock,
// as Rust's File::lock_shared and File::lock do on Unix. Asked for the
// exclusive lock while it holds the shared one, flock lets go of that one
// first: two kcodex both waiting to write do not wait for each other.
// Closing f lets go.
func lockFile(f *os.File, exclusive bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if err != syscall.EINTR {
			return err
		}
	}
}
