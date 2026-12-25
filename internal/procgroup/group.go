//go:build darwin || linux

package procgroup

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Lesson 75: a process group that is to go, as a whole, and politely.

// Memory is how much memory the processes of the group pgid take up
// together, in bytes. What two of them share counts twice.
func Memory(pgid int) uint64 {
	var sum uint64
	for _, pid := range Members(pgid) {
		n, _ := Resident(pid)
		sum += n
	}
	return sum
}

// Exited waits until p, a child of this process, has ended, and leaves it
// for Wait: a zombie. As long as it is one, its number is taken, and with it
// the number of its group. Once it has been waited for, the system may give
// the number to any new process: a signal to the group then hits whoever has
// it. So a group is ended after Exited, and before Wait.
//
// A cmd.Wait at the same time would take p away: Exited is to return first.
func Exited(p *os.Process) error {
	const pid = 1       // P_PID
	var info [16]uint64 // a siginfo_t, that nobody reads
	const options = syscall.WEXITED | syscall.WNOWAIT
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, pid, uintptr(p.Pid), uintptr(unsafe.Pointer(&info)), options, 0, 0)
		switch errno {
		case 0:
			return nil
		case syscall.EINTR:
		default:
			return os.NewSyscallError("waitid", errno)
		}
	}
}

// step is how often End looks whether anybody is left.
const step = 2 * time.Millisecond

// End ends the group that p leads, and returns when nobody of it runs any
// more. First it asks: SIGTERM is a signal a program can answer, by removing
// its lock, its half-written file, its own children. Whoever still runs after
// grace is killed. p is not to have been waited for yet (Exited).
//
// It ends the group, not all that p ever started: a process that made a group
// of its own (setsid, setpgid, a shell with job control) is out of reach.
func End(p *os.Process, grace time.Duration) error {
	if err := signal(p, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) && !errors.Is(err, syscall.EPERM) {
		return err // it leads none; EPERM is what macOS says of a group of the dead
	}
	for end := time.Now().Add(grace); len(Members(p.Pid)) > 0; time.Sleep(step) {
		if time.Now().After(end) {
			break
		}
	}
	// Once more even if nobody is left: a child that was being started when
	// its parent died may have come in since (Kill).
	for end := time.Now().Add(killTime); ; {
		_ = signal(p, syscall.SIGKILL)
		time.Sleep(step)
		left := Members(p.Pid)
		if len(left) == 0 {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("%d of its processes cannot be killed", len(left))
		}
	}
}
