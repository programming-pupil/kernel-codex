package main

import (
	"os"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/spill"
)

// outputsDir is where a run saves the outputs that are too long for the model.
// Those of a session that is kept go into kcodex's home, as its file does. Those
// of an ephemeral one go into a folder of the system's for what is temporary, of
// this run alone: tidy removes it, and if the run is killed before, the system
// does, some day. Lesson 92.
func outputsDir(ephemeral bool) (dir string, tidy func(), err error) {
	if ephemeral {
		if dir, err = os.MkdirTemp("", "kcodex-outputs-"); err != nil {
			return "", func() {}, err
		}
		return dir, func() { _ = os.RemoveAll(dir) }, nil
	}
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return "", func() {}, err
	}
	return filepath.Join(home, spill.SubDir), func() {}, nil
}
