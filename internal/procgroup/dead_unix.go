//go:build unix && !darwin

package procgroup

// allDead: nowhere else is a signal to the dead refused. What is not permitted is not.
func allDead(int) bool { return false }
