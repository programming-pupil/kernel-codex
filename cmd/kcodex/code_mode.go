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

// giveCodeMode gives ac the tools exec and wait (Lesson 72), if the feature
// code_mode is on, or code_mode_only, which is no use without it. Beside the other tools or
// alone, the model catalog says, unless code_mode_only does (Lesson 71).
// code_mode set to false is the last word: an administrator may have set it.
func giveCodeMode(ac *kc.Config, cfg config.Values) {
	set := knownFeatures(cfg.Features)
	only, said := set[features.CodeModeOnly]
	if on, set := set[features.CodeMode]; !on && (set || !only) {
		return
	}
	ac.Tools = append(slices.Clip(ac.Tools), kc.CodeModeWait(), kc.CodeMode())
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

// waited is what c, a call of wait, asks for: which script, how long to wait
// for it at most, 0 if it does not say, and whether to stop it. Lesson 72.
func waited(c codexapi.Item) (id string, most time.Duration, stop, ok bool) {
	var args struct {
		CellID    string `json:"cell_id"`
		Yield     int64  `json:"yield_time_ms"`
		Terminate bool   `json:"terminate"`
	}
	if c.QualifiedName() != tools.CodeModeWaitName || json.Unmarshal([]byte(c.Arguments), &args) != nil {
		return "", 0, false, false
	}
	return harmless(args.CellID), time.Duration(args.Yield) * time.Millisecond, args.Terminate, true
}

// waiting prints a call of wait as it starts.
func (p *execPrinter) waiting(c codexapi.Item, id string, most time.Duration, stop bool) {
	what := "waiting for script " + id
	if stop {
		what = "stopping script " + id
	} else if most > 0 {
		what += ", " + most.String() + " at most"
	}
	fmt.Fprintln(p.w, p.style(what, bold))
	p.shown = c.CallID
}

// scriptSays prints what script id said by itself (notify), as the model is
// about to read it. While a call waits for the script, it is in the output
// of that call. Lesson 73.
func (p *execPrinter) scriptSays(id int, text string) {
	fmt.Fprintln(p.w, p.style(fmt.Sprintf("script %d says:", id), bold))
	p.lines(harmless(text), shownLines, dim)
	p.shown = ""
}

// leftRunning says that the model's scripts ids still ran when it was done,
// and that they do not any more: its answer may count on what they were to
// do. Lesson 72.
func (p *execPrinter) leftRunning(ids []int) {
	if len(ids) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	which, were := "script", "was"
	if len(ids) > 1 {
		which, were = "scripts", "were"
	}
	fmt.Fprintf(p.w, "%s %s %s %s still running, and stopped with the session: what the answer says of it may not be done\n", p.style("warning:", yellow, bold),
		which, strings.Trim(strings.ReplaceAll(fmt.Sprint(ids), " ", ", "), "[]"), were)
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
