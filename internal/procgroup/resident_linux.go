package procgroup

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Resident is how much memory the process pid takes up, in bytes; false: it
// is gone, or not ours to look at. statm has it in pages, second.
func Resident(pid int) (uint64, bool) {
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

// Members are the processes of the group pgid that still run. One that has
// ended, and that nobody has waited for, is not among them: there is nothing
// left of it but its number. Linux has no list of a group: this reads the
// stat of every process there is.
func Members(pgid int) []int {
	dir, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(-1)
	var out []int
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue // it has just ended
		}
		if group, runs := groupOf(string(b)); runs && group == pgid {
			out = append(out, pid)
		}
	}
	return out
}

// groupOf reads the group of a process from its stat, "PID (NAME) STATE
// PARENT GROUP …", and whether it still runs. A name may hold anything,
// brackets and spaces too: what counts is after the last bracket.
func groupOf(stat string) (pgid int, runs bool) {
	f := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(f) < 3 {
		return 0, false
	}
	pgid, err := strconv.Atoi(f[2])
	return pgid, err == nil && f[0] != "Z" && f[0] != "X"
}
