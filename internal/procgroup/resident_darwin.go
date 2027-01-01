package procgroup

import (
	"errors"
	"syscall"
	"unsafe"
)

// Resident is how much memory the process pid takes up, in bytes; false: it
// is gone, or not ours to look at. What proc_pidinfo(PROC_PIDTASKINFO) does,
// <sys/proc_info.h>: it costs less than a microsecond.
func Resident(pid int) (uint64, bool) {
	n, err := resident(pid)
	return n, err == nil
}

func resident(pid int) (uint64, error) {
	const pidInfo, taskInfo = 2, 4
	var info struct {
		Virtual, Resident uint64
		_                 [80]byte
	}
	n, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, pidInfo, uintptr(pid), taskInfo, 0,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if n != unsafe.Sizeof(info) {
		return 0, errno
	}
	return info.Resident, nil
}

// Members are the processes of the group pgid that still run. One that has
// ended, and that nobody has waited for, is not among them: there is nothing
// left of it but its number. What proc_listpids(PROC_PGRP_ONLY) does.
func Members(pgid int) []int {
	const listPids, pgrpOnly = 1, 2
	pids := make([]int32, 64)
	for {
		n, _, _ := syscall.Syscall6(syscall.SYS_PROC_INFO, listPids, pgrpOnly, uintptr(pgid), 0,
			uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids))*4)
		if int(n) == len(pids)*4 { // there may be more
			pids = make([]int32, 2*len(pids))
			continue
		}
		pids = pids[:max(int(n), 0)/4]
		break
	}
	var out []int
	for _, pid := range pids {
		if _, err := resident(int(pid)); errors.Is(err, syscall.ESRCH) { // ended
			continue
		}
		out = append(out, int(pid))
	}
	return out
}

// allDead says whether the group pgid, to which a signal was not permitted, is one in which
// nobody runs any more. macOS says EPERM of it as long as there is a number of the group: until
// its dead have been waited for, and for a moment after that.
func allDead(pgid int) bool { return len(Members(pgid)) == 0 }
