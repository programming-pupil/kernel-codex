//go:build !unix

package remember

import "os"

// lockFile takes no lock where kcodex has no flock: of two kcodex that keep something at the
// same moment, what one of them kept may be lost, and is asked about again.
func lockFile(*os.File) error { return nil }
