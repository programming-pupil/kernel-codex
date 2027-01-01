//go:build !unix

package rollout

import "os"

// tryLock takes no lock where kcodex has no flock: two kcodex may write
// the same session at once. The config's lock does the same (Lesson 30).
func tryLock(*os.File, bool) (bool, error) { return true, nil }

func unlock(*os.File) {}
