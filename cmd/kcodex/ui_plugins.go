package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/pluginhost"
)

// Lesson 75: the lines that other programs write between the steps.

// uiPluginWait is how long exec waits at the end of a turn for the plugins to
// have their say of it. One that hangs is given up before that.
var uiPluginWait = 2 * time.Second

// uiPlugins are the plugins to run.
func uiPlugins(cfg config.Values, w io.Writer) []pluginhost.Plugin {
	all := cfg.Plugins()
	if len(all) > 0 && !features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.UIPlugins) {
		fmt.Fprintln(w, "kcodex: warning: [ui_plugins] is set, but not used: the feature ui_plugins is off (kcodex features enable ui_plugins)")
		return nil
	}
	return all
}

// startPlugins starts them, with the first state there is to tell of. What
// they say goes to the screen, and nowhere else: not to the session's file,
// and not to the model.
func (p *execPrinter) startPlugins(plugins []pluginhost.Plugin, cwd, model, effort string) {
	if len(plugins) == 0 {
		return
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state = pluginhost.State{Cwd: cwd, Model: model, Effort: effort, Running: true}
	p.since = time.Now()
	p.plugins = pluginhost.New(plugins, p.pluginSays)
	p.updatePlugins()
}

// updatePlugins tells the plugins how things stand. The caller holds p.mu:
// it never waits.
func (p *execPrinter) updatePlugins() {
	if p.plugins == nil {
		return
	}
	p.state.Seconds = time.Since(p.since).Round(time.Millisecond).Seconds()
	here := p.used() // Lesson 89
	u := here.Sum()
	p.state.Requests, p.state.InputTokens, p.state.OutputTokens, p.state.CachedTokens = here.Requests(), int(u.Input), int(u.Output), int(u.Cached)
	p.plugins.Update(p.state)
}

// turnOver tells them whether a turn runs, and at its end waits for what they
// have to say, but not for long.
func (p *execPrinter) turnOver(over bool) {
	if p.plugins == nil {
		return
	}
	p.mu.Lock()
	if p.state.Running == over {
		p.state.Running = !over
		p.updatePlugins()
	}
	p.mu.Unlock()
	if over {
		for _, name := range p.plugins.Settle(uiPluginWait) {
			p.pluginSays(pluginhost.Line{Plugin: name, Err: fmt.Errorf("no answer yet, and kcodex does not wait any longer")})
		}
	}
}

// pluginSays prints a plugin's line.
func (p *execPrinter) pluginSays(l pluginhost.Line) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shown = "" // a call's result is to say again whose it is
	name := p.style("["+l.Plugin+"]", cyan)
	if l.Err != nil {
		fmt.Fprintln(p.w, name, p.style("plugin: "+l.Err.Error(), yellow))
		return
	}
	fmt.Fprintln(p.w, name, p.style(l.Text, dim))
}

// closePlugins ends them.
func (p *execPrinter) closePlugins() {
	if p.plugins != nil {
		p.plugins.Close()
	}
}

func pluginNames(plugins []pluginhost.Plugin) string {
	var names []string
	for _, p := range plugins {
		names = append(names, p.Name)
	}
	return strings.Join(names, ", ")
}
