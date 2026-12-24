package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/features"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 70: scripts, for kcodex exec.

// giveCodeMode gives ac the tool exec, if the feature code_mode is on, or
// code_mode_only, which is no use without it. Beside the other tools or
// alone, the model catalog says, unless code_mode_only does (Lesson 71).
// code_mode set to false is the last word: an administrator may have set it.
func giveCodeMode(ac *kc.Config, cfg config.Values) {
	set := knownFeatures(cfg.Features)
	only, said := set[features.CodeModeOnly]
	if on, set := set[features.CodeMode]; !on && (set || !only) {
		return
	}
	ac.Tools = append(slices.Clip(ac.Tools), kc.CodeMode())
	switch {
	case only:
		ac.ToolMode = kc.ToolModeCodeModeOnly
	case said:
		ac.ToolMode = kc.ToolModeCodeMode
	}
}

// scriptOf is the script that c runs, if it is a call of exec.
func scriptOf(c codexapi.Item) (string, bool) {
	if c.QualifiedName() != tools.CodeModeName {
		return "", false
	}
	if c.Type == "custom_tool_call" {
		return c.Input, true
	}
	var args struct{ Code string }
	err := json.Unmarshal([]byte(c.Arguments), &args)
	return args.Code, err == nil
}

const (
	scriptLines = 12 // of a script, for the person to see what is run
	shownLines  = 8  // of what it showed
)

// script prints a script as it starts.
func (p *execPrinter) script(c codexapi.Item, source string) {
	fmt.Fprintf(p.w, "%s\n%s\n", p.style("script", italic, magenta), p.style(tools.CodeModeName, bold))
	p.lines(harmless(strings.Trim(source, "\n")), scriptLines, bold)
	p.shown = c.CallID
}

// showed is what the model reads of a script without its first three lines:
// that it is done, and how long it took, is printed already.
func showed(output string) string {
	_, rest, ok := strings.Cut(output, "\nOutput:\n")
	if !ok {
		return output
	}
	return rest
}

// made prints a call that a script made, as it starts: one line, for a
// script makes many.
func (p *execPrinter) made(c codexapi.Item) {
	line := []rune(c.QualifiedName() + " " + oneLine(arguments(c)))
	if len(line) > 100 {
		line = append(line[:100], '…')
	}
	fmt.Fprintln(p.w, p.style("  "+string(line), dim))
	p.shown = ""
}

// madeDone prints the end of one, if there is something to say of it: that
// it failed, was stopped, or took a while.
func (p *execPrinter) madeDone(ev engine.ToolDone, failed bool, took time.Duration) {
	name := "  " + ev.Call.QualifiedName()
	drawn, drew := p.drawn[ev.Call.CallID]
	switch {
	case ev.Aborted:
		fmt.Fprintln(p.w, p.style(name+" aborted after "+duration(took), red))
	case failed:
		fmt.Fprintln(p.w, p.style(name+" failed in "+duration(took)+":", red))
		p.lines("  "+strings.ReplaceAll(harmless(readable(ev)), "\n", "\n  "), 3, red)
	case drew: // Lesson 69: whole, for the path in it
		delete(p.drawn, ev.Call.CallID)
		fmt.Fprintln(p.w, "  "+strings.ReplaceAll(drawn, "\n", "\n  "))
	case took >= time.Second:
		fmt.Fprintln(p.w, p.style(name+" succeeded in "+duration(took), green))
	default:
		return
	}
	p.shown = ""
}
