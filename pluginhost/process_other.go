//go:build !darwin && !linux

package pluginhost

import (
	"errors"
	"io"
	"time"
)

// open starts nothing: a plugin that cannot be ended with all it has started
// is not to be started.
func open(Plugin, time.Duration, *keeper) (*process, error) {
	return nil, errors.New("plugins run on macOS and Linux only")
}

// ServeKeeper is what a program that has a Host calls first thing in main. It
// does nothing here.
func ServeKeeper([]string, io.Reader) bool { return false }

type keeper struct{}

func (*keeper) close() {}
