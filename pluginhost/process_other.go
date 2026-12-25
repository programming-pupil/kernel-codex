//go:build !darwin && !linux

package pluginhost

import (
	"errors"
	"time"
)

// open starts nothing: a plugin that cannot be ended with all it has started
// is not to be started.
func open(Plugin, time.Duration) (*process, error) {
	return nil, errors.New("plugins run on macOS and Linux only")
}
