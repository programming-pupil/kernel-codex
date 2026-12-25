package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/programming-pupil/kernel-codex/pluginhost"
)

// Lesson 75: [ui_plugins.<name>], the programs that may write a line into
// kcodex's screen. Codex has no such table: nothing starts its plugin host
// yet. What writes a line into its screen is an MCP server, named in [tui]
// status_line_provider, and a project may not name one there either.

// UIPlugin is one [ui_plugins.<name>] table.
type UIPlugin struct {
	// Command is the program: an absolute path, for kcodex may run
	// anywhere, and a name would be looked for in whatever PATH is there.
	Command string `toml:"command"`
	// Args is what it is started with.
	Args []string `toml:"args"`
}

// maxUIPlugins is how many there may be: each is a process, and a line.
const maxUIPlugins = 8

var uiPluginName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// Plugins are the config's plugins, by name.
func (v Values) Plugins() []pluginhost.Plugin {
	var out []pluginhost.Plugin
	for _, name := range slices.Sorted(maps.Keys(v.UIPlugins)) {
		p := v.UIPlugins[name]
		out = append(out, pluginhost.Plugin{Name: name, Command: p.Command, Args: p.Args})
	}
	return out
}

// checkUIPlugins checks them, whether or not the feature is on.
func (s *Stack) checkUIPlugins(v Values) error {
	if n := len(v.UIPlugins); n > maxUIPlugins {
		return fmt.Errorf("config: ui_plugins: %d of them, and there may be %d", n, maxUIPlugins)
	}
	for _, p := range v.Plugins() {
		key := "ui_plugins." + p.Name
		if !uiPluginName.MatchString(p.Name) {
			return fmt.Errorf("config: ui_plugins: %q%s is no name for one: up to 32 letters, digits, - and _", p.Name, s.from(key))
		}
		key += ".command"
		if p.Command == "" {
			return errors.New("config: " + key + " is not set")
		}
		if !filepath.IsAbs(p.Command) {
			return fmt.Errorf("config: %s = %s%s: want an absolute path", key, Format(p.Command), s.from(key))
		}
	}
	return nil
}
