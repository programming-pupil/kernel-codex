//go:build !unix

package unifiedexec

import (
	"errors"
	"os"
	"os/exec"
)

// ownGroup does nothing here: no process groups. Stopping a command stops
// the shell alone.
func ownGroup(*exec.Cmd) {}

// groupSignals returns how to interrupt p and how to kill it. There is
// no SIGINT to send here.
func groupSignals(p *os.Process) (interrupt, kill func() error) {
	return func() error { return errors.New("interrupting a command is not supported here") },
		func() error {
			if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				return err
			}
			return nil
		}
}

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
