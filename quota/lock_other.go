//go:build !unix

package quota

import (
	"os"
	"time"
)

// tryLock takes no lock where kcodex has no flock: of two processes that hear
// something at the same moment, one may write over what the other did, until
// it hears the next thing.
func tryLock(*os.File, time.Duration) error { return nil }
