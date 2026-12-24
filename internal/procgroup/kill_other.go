//go:build !unix

// Package procgroup kills a command together with all it started: the
// whole process group.
package procgroup

import "os"

// Kill kills p alone: there are no process groups here.
func Kill(p *os.Process) error { return p.Kill() }
