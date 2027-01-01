//go:build unix

package remember

import (
	"os"
	"syscall"
)

// lockFile takes the exclusive lock on f, waiting for it. Closing f lets go.
func lockFile(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			return err
		}
	}
}
