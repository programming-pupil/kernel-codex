//go:build !darwin && !linux

package unifiedexec

import (
	"errors"
	"os"
	"os/exec"
)

// errNoPTY is what a command that asks for a terminal gets on a system
// kcodex has no pseudoterminal for. Codex has one on Windows too
// (ConPTY).
var errNoPTY = errors.New("a terminal (tty=true) is not supported on this system")

func openPTY() (master, slave *os.File, err error) { return nil, nil, errNoPTY }

func interruptForeground(*os.File) error { return errNoPTY }

func reply(*os.File, []byte) {}

func attach(*exec.Cmd, *os.File) {}
