//go:build !unix

package patch

import "io/fs"

func links(fs.FileInfo) uint64 { return 1 }

func sameOwner(_, _ fs.FileInfo) bool { return true }
