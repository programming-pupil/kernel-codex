//go:build unix

package whereis

import (
	"fmt"
	"io/fs"
	"syscall"

	"github.com/programming-pupil/kernel-codex/access"
)

// ID is which file info is about: the disk it is on, and its number there. path is only for a system
// that does not say.
func ID(info fs.FileInfo, _ string) access.ID {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return access.ID(fmt.Sprintf("%x:%x", st.Dev, st.Ino))
	}
	return ""
}

// Names is how many names the file has: with more than one, whoever writes to it writes to a file that is
// somewhere else too, and nothing in this name says so.
func Names(info fs.FileInfo) int {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && info.Mode().IsRegular() {
		return int(st.Nlink)
	}
	return 1
}
