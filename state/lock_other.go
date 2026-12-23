//go:build !unix

package state

import "os"

// lockFile takes no lock where kcodex has no flock: two kcodex processes
// changing the index at once may lose one's change. In one process the
// Index's mutex still makes them one at a time.
func lockFile(*os.File) error { return nil }
