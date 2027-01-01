//go:build !unix

package whereis

import (
	"io/fs"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
)

// ID is which file info is about. This system does not say, but for its path, in which the size of the
// letters does not matter.
func ID(_ fs.FileInfo, path string) access.ID { return access.ID(strings.ToLower(path)) }

// Names is how many names the file has: this system does not say.
func Names(fs.FileInfo) int { return 1 }
