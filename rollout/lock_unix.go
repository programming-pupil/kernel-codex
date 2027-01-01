//go:build unix

package rollout

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes a lock on f, exclusive or shared, if it can at once: flock
// with LOCK_NB, as Rust's File::try_lock and try_lock_shared do on Unix.
// It reports whether it took it; another process's lock, or another open
// file's in this one, is no error. letGo lets go.
func tryLock(f *os.File, exclusive bool) (bool, error) {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		case errors.Is(err, syscall.EINTR):
			continue
		}
		return false, err
	}
}

// unlock lets go of the lock on f, and of all copies of f.
func unlock(f *os.File) { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
