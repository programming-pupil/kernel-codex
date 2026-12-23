//go:build unix

package state

import (
	"os"
	"syscall"
)

// lockFile takes the exclusive lock on f, waiting for it: flock, as the
// config's lock (config/installation_lock_unix.go). Closing f lets go.
func lockFile(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			return err
		}
	}
}
