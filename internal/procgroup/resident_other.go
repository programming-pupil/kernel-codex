//go:build !darwin && !linux

package procgroup

// Resident is not known here.
func Resident(int) (uint64, bool) { return 0, false }
