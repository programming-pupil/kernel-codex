//go:build !unix

package config

import "os"

// lockFile takes no lock where kcodex has no flock: two kcodex making the
// first id at once may each write one, and the last one stays.
func lockFile(*os.File, bool) error { return nil }
