package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/patch"
	"github.com/programming-pupil/kernel-codex/plan"
	"github.com/programming-pupil/kernel-codex/pluginhost"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/turndiff"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// execPrinter shows a turn to the person who ran kcodex exec, on stderr,
// from the events the engine reports. debug turn prints the same events
// for someone looking inside kcodex; this one prints what a user wants to
// follow: what the model says, which tool runs, how it went, how long it
// took, and in the end the tokens. It prints an item once it is whole, not
// word by word, as Codex's exec does (EventProcessorWithHumanOutput).
type execPrinter struct {
	// mu is for the two goroutines that print while the turn runs: Run's,
	// with the turn's events (print), and the one that asks the user
	// (exec_ask.go). Lesson 61.
	mu    printLock
	w     io.Writer
	color bool
	// model is the model's catalog entry, for the header. Lesson 22.
	model models.Info
	// params are what the requests send by that entry: the header says
	// the summary and the tier asked for, if any. hideReasoning keeps the
	// summaries that come back from being printed (hide_agent_reasoning).
	// Lesson 24.
	params        models.Params
	hideReasoning bool
	// provider is the id of the provider the requests go to. Lesson 26.
	provider string
	// session is the session's id, the last line of the header, as in
	// Codex's: its file's name ends with it. Lesson 38.
	session string
	// search is how the model may search the web, for the header. Lesson 64.
	search kc.WebSearch
	// imageGen is how pictures are made, for the header, and drawn what
	// there is to say of each, by its call, until the call is done. Lesson
	// 69.
	imageGen kc.ImageGenConfig
	drawn    map[string]string
	// cuts are the results the model got a part of, by their calls, until the
	// call is done; ran the names of the calls that are. Lesson 91.
	cuts map[string]engine.OutputCut
	ran  map[string]string
	// workdir is where the turn runs, for the header: where a session
	// resumed last ran (Lesson 39); "": the working directory.
	workdir string
	// goOn, if not "", is the turn suspended that goes on, with no prompt
	// (Lesson 40).
	goOn string
	// attached are the pictures that go with the prompt, a line each
	// (Lesson 60).
	attached []string

	// plugins are the programs that write a line between the steps, for the
	// header their names, state what they are told, and since when kcodex
	// has been at it (ui_plugins.go). Lesson 75.
	plugins     *pluginhost.Host
	pluginNames string
	state       pluginhost.State
	since       time.Time
	used        func() kc.Account // what exec has used so far: Session.SpentHere

	open int // the questions exec resume asks again, in place of a prompt. Lesson 62
	// compact: the prompt is what exec compact is to keep. Lesson 95.
	compact bool
	// handing: the prompt is what exec handoff is to hand off for; from is what the session
	// was opened with, by exec -from, now or before. Lesson 109.
	handing bool
	from    *kc.Brief
	// anew: exec compact -no-summary. Lesson 107.
	anew bool
	// ephemeral: the session has no file. Lesson 107.
	ephemeral bool
	diff      turndiff.Diff // what the turn has changed so far. Lesson 57

	// buffering is whether the safety buffering has been said: the server
	// says it again and again while its checks go on. Lesson 36.
	buffering bool

	// Lesson 13: calls may run side by side, and items come one by one.
	started  map[string]time.Time // when each running call started, by call_id
	shown    string               // the call whose name was printed last, if nothing came after it
	streamed bool                 // this reply's items came as ItemReceived: printed already

	// Lesson 110: exec_approve.go.
	approvals string // for the header: who is asked before something runs
	// permissions is for the header: what the model may read and write is not what it is for everybody (Lesson 119).
	permissions string
	yolo        bool   // nobody is
	rules       string // for the header: the project's files whose rules the model is told
	// commandRules is for the header too: where the rules for commands are from. Lesson 115.
	commandRules string
	asked        string // the call the user was asked about last: it is on the screen
	// unasked are the calls that nobody was asked about, for when one does not run. Lesson 114.
	unasked map[string]approval.Request
}

// The ANSI codes execPrinter uses when color is on.
const (
	bold    = "1"
	dim     = "2"
	italic  = "3"
	red     = "31"
	green   = "32"
	yellow  = "33"
	magenta = "35"
	cyan    = "36"
)

// style wraps s in the codes, if color is on and there are any.
func (p *execPrinter) style(s string, codes ...string) string {
	if !p.color || s == "" || len(codes) == 0 {
		return s
	}
	return "\x1b[" + strings.Join(codes, ";") + "m" + s + "\x1b[0m"
}

// header says what kcodex is about to do: where, with which model and
// tools, and the prompt it got (its first lines, if it is long). With the
// model's catalog entry (p.model), it says its window too: the part of it
// left for the input (Lesson 22).
func (p *execPrinter) header(model, effort string, tools []codexapi.Tool, prompt string) {
	wd := p.workdir
	if wd == "" {
		wd, _ = os.Getwd()
	}
	var names []string
	for _, t := range tools {
		names = append(names, t.QualifiedNames()...)
	}
	fmt.Fprintf(p.w, "kcodex %s\n--------\n", version)
	lines := [][2]string{{"workdir", wd}, {"model", model}}
	if m := p.model; m.ResolvedContextWindow() > 0 {
		lines = append(lines, [2]string{"context window", fmt.Sprintf("%s tokens (%d%% of %s)",
			thousands(int(m.UsableContextWindow())), m.EffectiveContextWindowPercent, thousands(int(m.ResolvedContextWindow())))})
	}
	lines = append(lines, [2]string{"provider", p.provider}, [2]string{"reasoning effort", effort})
	if s := p.params.Summary; s != "" {
		lines = append(lines, [2]string{"reasoning summaries", s})
	}
	if t := p.params.ServiceTier; t != "" {
		lines = append(lines, [2]string{"service tier", t})
	}
	lines = append(lines, [2]string{"tools", strings.Join(names, ", ")})
	if p.approvals != "" { // Lesson 110
		lines = append(lines, [2]string{"approvals", p.approvals})
	}
	if p.permissions != "" { // Lesson 119
		lines = append(lines, [2]string{"permissions", p.permissions})
	}
	if p.rules != "" { // Lesson 114
		lines = append(lines, [2]string{"project rules", p.rules})
	}
	if p.commandRules != "" { // Lesson 115
		lines = append(lines, [2]string{"command rules", p.commandRules})
	}
	if s := searchHeader(tools, p.search); s != "" { // Lessons 63 and 64
		lines = append(lines, [2]string{"web search", s})
	}
	if s := imageGenHeader(tools, p.imageGen); s != "" { // Lesson 69
		lines = append(lines, [2]string{"image generation", s})
	}
	if p.pluginNames != "" { // Lesson 75
		lines = append(lines, [2]string{"ui plugins", p.pluginNames})
	}
	if p.session != "" {
		lines = append(lines, [2]string{"session id", p.session})
	}
	if b := p.from; b != nil && b.From.Session != "" { // Lesson 109
		lines = append(lines, [2]string{"opened from", b.From.Session})
	}
	for _, kv := range lines {
		fmt.Fprintf(p.w, "%s %s\n", p.style(kv[0]+":", bold), kv[1])
	}
	if p.goOn != "" { // no prompt: a turn suspended goes on (Lesson 40)
		fmt.Fprintf(p.w, "--------\n%s\n", p.style("turn "+p.goOn+", suspended, goes on", dim))
		return
	}
	if p.open > 0 { // no prompt either: questions to answer (Lesson 62)
		fmt.Fprintf(p.w, "--------\n%s\n", p.style(plural(p.open, "question")+" of the model's not answered yet", dim))
		return
	}
	if p.compact { // Lesson 95
		does := "makes the conversation short"
		if p.anew {
			does = "starts a new context window"
		}
		fmt.Fprintf(p.w, "--------\n%s\n", p.style(does, dim))
		if prompt != "" {
			fmt.Fprintln(p.w, p.style("to keep above all:", bold))
			p.lines(prompt, 10)
		}
		return
	}
	if p.handing { // Lesson 109
		fmt.Fprintf(p.w, "--------\n%s\n%s\n", p.style("hands off, for this job:", dim), p.style("next", bold))
		p.lines(prompt, 10)
		return
	}
	fmt.Fprintf(p.w, "--------\n%s\n", p.style("user", cyan))
	for _, line := range p.attached {
		fmt.Fprintln(p.w, line)
	}
	p.lines(prompt, 10)
}

// suspended says the turn was suspended, and how to go on with it.
func (p *execPrinter) suspended(turn string) {
	fmt.Fprintln(p.w, p.style("turn "+turn+" suspended: kcodex exec resume "+p.session+" goes on with it", dim))
}

// print is the engine's Notify.
func (p *execPrinter) print(ev engine.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch ev := ev.(type) {
	case engine.RequestSent:
		p.streamed = false
	case engine.ItemReceived: // Streaming: each item as it comes (Lesson 13)
		p.streamed = true
		p.item(ev.Item)
	case engine.ReplyReceived:
		if !p.streamed { // AfterComplete: the items come all at once, here
			for _, it := range ev.Reply.Output {
				p.item(it)
			}
		}
		p.updatePlugins()
	case engine.InputRecorded: // Lesson 73
		if cell, text, ok := ev.Item.Notice(); ok {
			p.scriptSays(cell, text)
		}
		for _, k := range []fragment.Kind{fragment.ContextReminder, fragment.ContextRoom} { // Lesson 106
			for words := range fragment.Said([]codexapi.Item{ev.Item}, k) {
				fmt.Fprintln(p.w, p.style("the model is told: "+clip(harmless(strings.TrimSpace(words)), 100), dim))
				p.shown = ""
			}
		}
	case engine.ToolWriting: // Lesson 56
		fmt.Fprintln(p.w, p.style("writing "+ev.Call.QualifiedName()+": "+ev.News, dim))
		p.shown = ""
	case engine.ToolStarted:
		if p.started == nil {
			p.started = map[string]time.Time{}
		}
		p.started[ev.Call.CallID] = time.Now()
		switch name := ev.Call.QualifiedName(); {
		case p.asked == ev.Call.CallID: // Lesson 110: the question said what it is
			p.shown = ev.Call.CallID
		case name == updatePlan: // its list says it all: PlanUpdate
		case name == requestUserInput, name == requestUserInputAsync: // the question does (exec_ask.go)
		case ev.Parent != "": // Lesson 70
			p.made(ev.Call)
		default:
			p.call(ev.Call)
		}
	case engine.ApprovalResolved: // Lesson 110
		if ev.By == approval.BySession {
			fmt.Fprintln(p.w, p.style("you agreed to this one before:", dim))
		}
		if ev.Kept != "" { // Lesson 116
			p.kept(ev)
		}
		if ev.ID == "" && len(ev.Request.Origins)+len(ev.Request.Rules) > 0 { // Lesson 114: with nobody there, nobody saw it
			if p.unasked == nil {
				p.unasked = map[string]approval.Request{}
			}
			p.unasked[ev.CallID] = ev.Request
		}
	case engine.ToolRefused: // Lesson 110
		p.refused(ev)
	case engine.OutputCut: // Lesson 91: said below the output
		if name, ok := p.ran[ev.CallID]; ok { // the calls before it took longer
			p.cut(ev, name+": ")
			return
		}
		if p.cuts == nil {
			p.cuts = map[string]engine.OutputCut{}
		}
		p.cuts[ev.CallID] = ev
	case engine.ToolDone:
		defer p.updatePlugins() // it may have changed a file
		defer p.done(ev.Call)
		since := time.Since(p.started[ev.Call.CallID])
		took := duration(since)
		delete(p.started, ev.Call.CallID)
		// Whether it failed, as the tool's runner said (Lesson 49): the
		// output may start with "error:" and be a file read out. Only a
		// runner that does not say leaves it to the words, which every
		// failure starts with (Registry.Run).
		failed := strings.HasPrefix(ev.Output, "error:")
		if ev.Success != nil {
			failed = !*ev.Success
		}
		if name := ev.Call.QualifiedName(); (name == updatePlan || name == requestUserInput || name == requestUserInputAsync) && !failed && !ev.Aborted {
			return // "Plan updated": the list is above (Lesson 58); so are the question and its answer (Lessons 61, 62)
		}
		if ev.Parent != "" { // Lesson 70
			p.madeDone(ev, failed, since)
			return
		}
		// Calls that run side by side end in any order: say which one
		// this is, unless its name is just above.
		_, script := scriptOf(ev.Call)
		_, _, _, waits := waited(ev.Call)
		if p.shown != ev.Call.CallID {
			if script { // Lesson 70: the script itself is further up
				fmt.Fprintln(p.w, p.style(tools.CodeModeName, bold))
			} else {
				p.call(ev.Call)
			}
		}
		p.shown = ""
		if ev.Aborted { // the turn was stopped while it ran: no result to show
			fmt.Fprintln(p.w, p.style(" aborted after "+took, red))
			return
		}
		if failed {
			fmt.Fprintln(p.w, p.style(" failed in "+took+":", red))
			if tools.IsImageGen(ev.Call.Namespace, ev.Call.Name) { // Lesson 69: whole, for what it may have cost comes last
				fmt.Fprintln(p.w, p.style(harmless(ev.Output), red))
				return
			}
			if script || waits {
				p.lines(harmless(showed(readable(ev))), shownLines, red)
				return
			}
			p.lines(readable(ev), 3, red)
			return
		}
		if id, on := tools.StillRuns(ev.Output); on && (script || waits) { // Lesson 72
			fmt.Fprintln(p.w, p.style(fmt.Sprintf(" script %d still runs after %s:", id, took), yellow))
			p.lines(harmless(showed(readable(ev))), shownLines, dim)
			return
		}
		fmt.Fprintln(p.w, p.style(" succeeded in "+took+":", green))
		if d, ok := p.drawn[ev.Call.CallID]; ok { // Lesson 69: whole, for a path cut short is none
			delete(p.drawn, ev.Call.CallID)
			fmt.Fprintln(p.w, d)
			return
		}
		if script || waits {
			p.lines(harmless(showed(readable(ev))), shownLines, dim)
			return
		}
		p.lines(readable(ev), 3, dim)
	case engine.Retrying: // Lesson 15
		fmt.Fprintln(p.w, p.style(retrying(ev), yellow))
	case engine.Compacting: // Lesson 96
		fmt.Fprintln(p.w, p.style(compacting(ev), yellow))
	case engine.CompactingAhead: // Lesson 104
		fmt.Fprintln(p.w, p.style(compactingAhead(ev), dim))
	case engine.AheadDropped:
		fmt.Fprintln(p.w, p.style(aheadDropped(ev), dim))
	case engine.HandingOff: // Lesson 109
		fmt.Fprintln(p.w, p.style(handingOff(ev), dim))
	case engine.HandedOn: // Lesson 98
		fmt.Fprintln(p.w, p.style(handedOn(ev), yellow))
	case engine.SummaryCut: // Lesson 97
		fmt.Fprintln(p.w, p.style(summaryCut(ev), yellow))
	case engine.NoSummary: // Lesson 95
		fmt.Fprintln(p.w, p.style(noSummary(ev), yellow))
	case engine.NotByServer: // Lesson 102
		fmt.Fprintln(p.w, p.style(notByServer(ev), yellow))
	case engine.ThoughtsLeftOut: // Lesson 103
		fmt.Fprintln(p.w, p.style(thoughtsLeftOut(ev), yellow))
	case engine.Moved: // Lesson 108
		fmt.Fprintln(p.w, p.style(moved(ev), yellow))
	case engine.NotRead:
		fmt.Fprintln(p.w, p.style(notRead(ev), yellow))
	case engine.Compacted:
		p.compacted(ev)
	case engine.Shortened: // Lesson 101
		fmt.Fprintln(p.w, p.style(shortened(ev), dim))
	case engine.FellBack: // Lesson 32
		fmt.Fprintln(p.w, p.style(fmt.Sprintf("falling back from WebSocket to HTTP: %v", ev.Err), yellow))
	case engine.Rerouted: // Lesson 36: Codex exec says it in the same words
		fmt.Fprintln(p.w, p.style(fmt.Sprintf("model rerouted: %s -> %s", ev.From, ev.To), yellow))
	case engine.VerificationRecommended: // Lesson 36
		fmt.Fprintln(p.w, p.style("verification recommended: "+strings.Join(ev.Programs, ", "), yellow))
	case engine.Warning: // Lesson 38: in Codex's words, its colors
		fmt.Fprintln(p.w, p.style("warning:", yellow, bold), ev.Message)
	case engine.ImageDrawn: // Lesson 69
		if p.drawn == nil {
			p.drawn = map[string]string{}
		}
		p.drawn[ev.CallID] = drawn(ev) // for its ToolDone
	case engine.PlanUpdate: // Lesson 58
		p.plan(ev.Update)
	case engine.TurnDiff: // Lesson 57: kept, for changes to print once
		p.diff = ev.Diff
	case engine.SafetyBuffering: // Lesson 36
		if !p.buffering {
			p.buffering = true
			fmt.Fprintln(p.w, p.style(buffering(ev), yellow))
		}
	}
}

// buffering says that the reply will be slow to come, and what would be
// faster. Codex's TUI says "Giving this request a little extra thought",
// and offers to retry with the faster model; Codex's exec says nothing.
func buffering(ev engine.SafetyBuffering) string {
	s := "safety buffering: giving this request a little extra thought"
	if why := append(append([]string(nil), ev.UseCases...), ev.Reasons...); len(why) > 0 {
		s += " (" + strings.Join(why, ", ") + ")"
	}
	if ev.FasterModel != "" {
		s += "; faster model: " + ev.FasterModel
	}
	return s
}

// retrying says that a request failed and when it goes out again. Codex
// says it as "Reconnecting... 1/5", or "Reconnecting... waiting for
// network", with the error after it.
func retrying(ev engine.Retrying) string {
	if ev.Offline {
		return fmt.Sprintf("waiting for the network, try %d in %s: %v", ev.Try, duration(ev.Wait), ev.Err)
	}
	return fmt.Sprintf("reconnecting %d/%d in %s: %v", ev.Try, ev.Max, duration(ev.Wait), ev.Err)
}

// item prints what the model said: a reasoning summary, or a message; and
// what the server searched for it. The calls are printed when they start,
// each next to its result.
func (p *execPrinter) item(it codexapi.Item) {
	switch it.Type {
	case "reasoning":
		if p.hideReasoning {
			return
		}
		for _, s := range it.Summary {
			fmt.Fprintln(p.w, p.style(s.Text, dim, italic))
		}
	case "message":
		fmt.Fprintf(p.w, "%s\n%s\n", p.style("kcodex", italic, magenta), messageText(it))
	case "web_search_call": // Lesson 63: in Codex exec's words
		fmt.Fprintln(p.w, p.style("web search:", bold), websearch.Describe(it))
	default:
		return
	}
	p.shown = ""
}

// call prints which tool a call runs, and with what.
func (p *execPrinter) call(c codexapi.Item) {
	if what, ok := webRun(c); ok { // Lesson 64: the same words, whoever searches
		fmt.Fprintln(p.w, p.style("web search:", bold), what)
		p.shown = c.CallID
		return
	}
	if what, ok := drawingCall(c); ok { // Lesson 69
		fmt.Fprintln(p.w, p.style("drawing, which takes a minute or two:", bold), what)
		p.shown = c.CallID
		return
	}
	if source, ok := scriptOf(c); ok { // Lesson 70
		p.script(c, source)
		return
	}
	if id, most, stop, ok := waited(c); ok { // Lesson 72
		p.waiting(c, id, most, stop)
		return
	}
	if d := asleep(c); d > 0 { // Lesson 68
		fmt.Fprintln(p.w, p.style("sleeping:", bold), "up to", d)
		p.shown = c.CallID
		return
	}
	args := " " + arguments(c)
	if c.Name == tools.NewContextName { // Lesson 107: the note, once there is a new window
		args = ""
	}
	fmt.Fprintf(p.w, "%s\n%s\n", p.style("tool", italic, magenta), p.style(c.QualifiedName()+args, bold))
	p.shown = c.CallID
}

// asleep is how long c, a call of clock.sleep, sleeps at most: 5m0s says
// more to a person than 300000. 0: it is no such call, or one that says
// nothing sensible. Lesson 68.
func asleep(c codexapi.Item) time.Duration {
	var args struct {
		Duration int64 `json:"duration_ms"`
	}
	if c.QualifiedName() != "clock.sleep" || json.Unmarshal([]byte(c.Arguments), &args) != nil {
		return 0
	}
	return time.Duration(args.Duration) * time.Millisecond
}

// updatePlan is the tool whose calls are shown as a list, not as calls.
const updatePlan = "update_plan"

// plan prints the model's plan, with Codex exec's marks: ✓ done, → in
// progress, • to do. Lesson 58.
func (p *execPrinter) plan(u plan.Update) {
	fmt.Fprintln(p.w, p.style("plan", italic, magenta))
	if u.Explanation != "" {
		p.lines(u.Explanation, 3, italic)
	}
	for _, s := range u.Steps {
		switch s.Status {
		case plan.Completed:
			fmt.Fprintf(p.w, "  %s %s\n", p.style("✓", green), s.Step)
		case plan.InProgress:
			fmt.Fprintf(p.w, "  %s %s\n", p.style("→", cyan), s.Step)
		default:
			fmt.Fprintf(p.w, "  %s\n", p.style("• "+s.Step, dim))
		}
	}
	p.shown = ""
}

// arguments is what a call is made with: its JSON, or, for a patch, which
// would be one long line of it, the files it is about. Lesson 55.
func arguments(c codexapi.Item) string {
	if c.QualifiedName() == "apply_patch" {
		text := c.Input // Lesson 56: a custom tool's input is the patch itself
		if c.Type == "function_call" {
			var args struct{ Input string }
			_ = json.Unmarshal([]byte(c.Arguments), &args)
			text = args.Input
		}
		if p, err := patch.Parse(text); err == nil {
			return p.String()
		}
	}
	if c.Type == "custom_tool_call" { // its first line: the rest is a screen of it
		first, rest, _ := strings.Cut(strings.TrimSpace(c.Input), "\n")
		if rest != "" {
			first += " …"
		}
		return first
	}
	return c.Arguments
}

// readable is a call's output for people: its text, and of each picture in it
// what it is, "[image: PNG, 320x192, 6.0 KB]", for a terminal has nothing
// better. Lesson 59.
func readable(ev engine.ToolDone) string {
	if ev.Parts == nil {
		if tools.IsWebRun(ev.Call.Namespace, ev.Call.Name) {
			return foundPages(ev.Output) // Lesson 64
		}
		return ev.Output
	}
	var lines []string
	for _, p := range ev.Parts {
		if p.Type == "input_image" {
			lines = append(lines, "[image: "+images.Describe(p.ImageURL)+"]")
		} else {
			lines = append(lines, p.Text)
		}
	}
	return strings.Join(lines, "\n")
}

// lines prints the first n lines of s, cut to a screen's width, and says
// how many more there are: a whole file read by a tool is for the model,
// not for the person watching.
func (p *execPrinter) lines(s string, n int, codes ...string) {
	all := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, line := range all {
		if i == n {
			fmt.Fprintln(p.w, p.style(fmt.Sprintf("… +%d lines", len(all)-n), dim))
			return
		}
		if utf8.RuneCountInString(line) > 100 {
			line = string([]rune(line)[:100]) + "…"
		}
		fmt.Fprintln(p.w, p.style(line, codes...))
	}
}

// serial is a writer for more than one goroutine: what one writes is not cut
// into by another. fmt's Fprint functions write once each. Lesson 75.
type serial struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *serial) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(b)
}

// spent prints what exec has used, the way Codex's exec counts it
// (blended_total): the input the cache did not cover, plus the output; then
// what that cost, and what the whole session has, if it went on from one
// (Lesson 89).
func (p *execPrinter) spent(here, session kc.Account, prices kc.Prices) {
	if u := here.Sum(); u.Total() > 0 {
		fmt.Fprintln(p.w, p.style(fmt.Sprintf("tokens used: %s = input %s - cached %s + output %s",
			grouped(u.Input-u.Cached+u.Output), grouped(u.Input), grouped(u.Cached), grouped(u.Output)), dim))
	}
	lines := costLines("cost", here, prices)
	if session.Requests() > here.Requests() {
		lines = append(lines, costLines("session", session, prices)...)
	}
	for _, l := range lines {
		fmt.Fprintln(p.w, p.style(l, dim))
	}
}

// failed says why the turn stopped; and, if a limit is why, what that means
// (quota.Keeper.Explain, Lesson 90). The server's words are a stranger's.
func (p *execPrinter) failed(err error, means []string) {
	fmt.Fprintln(p.w, p.style("ERROR:", red, bold), harmless(err.Error()))
	for _, l := range means {
		fmt.Fprintln(p.w, l)
	}
}

// interrupted says the turn was stopped on purpose.
func (p *execPrinter) interrupted() {
	fmt.Fprintln(p.w, p.style("turn interrupted", dim))
}

// messageText is the text of a message from the model.
func messageText(it codexapi.Item) string {
	var b strings.Builder
	for _, c := range it.Content {
		if c.Type == "output_text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// duration is d the way a person reads it: 3ms, 1.2s.
func duration(d time.Duration) string {
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
}

// thousands writes n with a comma every three digits: 12,345.
func thousands(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// wantColor decides whether to color stderr: "always", "never", or
// "auto", which colors a terminal only, and not if NO_COLOR is set (see
// no-color.org) or the terminal says it is dumb. Codex's exec has the
// same three (--color, exec/src/cli.rs).
func wantColor(mode string, stderr io.Writer) (bool, error) {
	switch mode {
	case "always":
		return true, nil
	case "never":
		return false, nil
	case "auto":
		return isTerminal(stderr) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb", nil
	}
	return false, fmt.Errorf("-color is auto, always or never, not %q", mode)
}

// done says below the output of call, if the model got a part of it, how much.
func (p *execPrinter) done(call codexapi.Item) {
	if c, ok := p.cuts[call.CallID]; ok {
		delete(p.cuts, call.CallID)
		p.cut(c, "")
		return
	}
	if p.ran == nil {
		p.ran = map[string]string{}
	}
	p.ran[call.CallID] = call.QualifiedName()
}

// cut says how much of a tool's output the model got: the few lines printed of
// it say nothing of that. Lesson 91.
func (p *execPrinter) cut(c engine.OutputCut, of string) {
	in := ""
	if c.Lines > 0 {
		in = fmt.Sprintf(" (%s lines in all)", thousands(c.Lines))
	}
	if c.ToFit { // Lesson 106
		in += "; there is no room for more"
	}
	switch { // Lesson 92
	case c.File != "" && c.NotSaved != "":
		in += "; only the start is in " + c.File + ": " + c.NotSaved
	case c.File != "":
		in += "; all of it is in " + c.File
	case c.NotSaved != "":
		in += "; it could not be saved: " + c.NotSaved
	}
	fmt.Fprintln(p.w, p.style(fmt.Sprintf("… %sthe model got the start and the end: %s of %s tokens%s", of, thousands(c.Read), thousands(c.Of), in), yellow))
	p.shown = ""
}
