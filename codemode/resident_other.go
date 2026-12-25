//go:build !darwin && !linux

package codemode

// resident is not known here: a script's process looks after itself alone.
func resident(int) (uint64, bool) { return 0, false }
