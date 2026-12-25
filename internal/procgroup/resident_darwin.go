package procgroup

import (
	"syscall"
	"unsafe"
)

// Resident is how much memory the process pid takes up, in bytes; false: it
// is gone, or not ours to look at. What proc_pidinfo(PROC_PIDTASKINFO) does,
// <sys/proc_info.h>: it costs less than a microsecond.
func Resident(pid int) (uint64, bool) {
	const pidInfo, taskInfo = 2, 4
	var info struct {
		Virtual, Resident uint64
		_                 [80]byte
	}
	n, _, _ := syscall.Syscall6(syscall.SYS_PROC_INFO, pidInfo, uintptr(pid), taskInfo, 0,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	return info.Resident, n == unsafe.Sizeof(info)
}
