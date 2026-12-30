//go:build !unix

package unifiedexec

import (
	"errors"
	"os"
	"os/exec"
)

// ownSession does nothing here: no sessions, no process groups. Stopping
// a command stops the shell alone.
func ownSession(*exec.Cmd) {}

func startCommand(cmd *exec.Cmd) error { return cmd.Start() }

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

// readWhatIsThere reads nothing here: a pipe has no deadline, so that nobody gets
// to call it.
func readWhatIsThere(*os.File, []byte, func([]byte)) {}

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
