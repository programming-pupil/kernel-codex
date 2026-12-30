//go:build unix

package quota

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// tryLock takes the exclusive lock on f, waiting for it for at most d: flock,
// as the index's lock (state/lock_unix.go), which waits for as long as it
// takes. Closing f lets go.
func tryLock(f *os.File, d time.Duration) error {
	for end := time.Now().Add(d); ; time.Sleep(5 * time.Millisecond) {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(end) {
			return err
		}
	}
}
