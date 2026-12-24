//go:build !unix

package patch

import "io/fs"

func linked(fs.FileInfo) bool { return false }

func sameOwner(_, _ fs.FileInfo) bool { return true }
