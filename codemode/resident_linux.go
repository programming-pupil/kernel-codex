package codemode

import (
	"fmt"
	"os"
)

// resident is how much memory the process pid takes up, in bytes; false: it
// is gone, or not ours to look at. statm has it in pages, second.
func resident(pid int) (uint64, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0, false
	}
	var all, pages uint64
	if n, _ := fmt.Sscan(string(b), &all, &pages); n < 2 {
		return 0, false
	}
	return pages * uint64(os.Getpagesize()), true
}
