package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/internal/columns"
	"github.com/programming-pupil/kernel-codex/internal/tty"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Lesson 110: the model wants to run a command, change files, or type at a
// program, and kcodex exec asks the user at the terminal it runs on. So the
// model has a shell there without -yolo. Where nobody can answer, it has none:
// a tool whose every call is refused is paid for in each request, and tried. Since
// Lesson 111 it has one for the commands that only look.
//
// Codex's exec asks nobody. Its policy is never, and what it lets run, its
// sandbox holds; a request that comes all the same it refuses ("command
// execution approval is not supported in exec mode", exec/src/lib.rs).

// hands is what the model may change things with.
type hands struct {
	shell bool // it has exec_command, write_stdin and apply_patch
	asks  bool // the user is asked about each call of them, at this terminal
	// looks: a command that only looks runs, and nobody is asked. So it has exec_command
	// and write_stdin with no shell too. Lesson 111.
	looks bool
	// ruled: so does one that a rule allows. Lesson 115.
	ruled bool
}

// handsFor says what exec gives the model: with -yolo everything, and nobody is
// asked; else, if the policy lets it ask and there is somebody at the terminal,
// the same, asked about; else a shell for what needs no asking. rules are those for
// commands.
func handsFor(yolo bool, cfg config.Values, rules config.CommandRules, stderr io.Writer) hands {
	if yolo {
		return hands{shell: true}
	}
	ask := cfg.ApprovalPolicy != kc.ApprovalNever && isTerminal(stdin) && isTerminal(stderr)
	looks := features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.ReadOnlyCommands)
	return hands{shell: ask, asks: ask, looks: looks, ruled: rules.Policy.Has(execpolicy.Allow) || rules.Saved != nil && rules.Saved.Rules().Has(execpolicy.Allow)}
}

// words are what the header says of it.
func (h hands) words() string {
	switch {
	case h.asks:
		if h.looks {
			return "you are asked before a command runs that may change something, a file is changed, or something is typed at a program"
		}
		return "you are asked before a command runs, a file is changed, or something is typed at a program"
	case h.shell:
		return "nobody is asked (-yolo)"
	case h.looks && h.ruled:
		return "nobody is asked: a command runs if all it does is look, or a rule allows it, and no other"
	case h.looks:
		return "nobody is asked: a command runs if all it does is look, and no other"
	case h.ruled:
		return "nobody is asked: a command runs if a rule allows it, and no other"
	}
	return ""
}

// yoloAllowed says why -yolo is not to be had, if an admin says which approval
// policies are.
func yoloAllowed(rules config.Rules, from func(key string) string) error {
	if rules.AllowedApprovalPolicies == nil {
		return nil
	}
	const key = "allowed_approval_policies"
	return fmt.Errorf("-yolo: with it no approval policy holds, and the requirements say which may (%s, %s)", key, from(key))
}

// How much of a request is shown before the user asks for all of it (v).
const (
	commandLines, commandChars = 20, 1600
	patchLines, patchChars     = 40, 4000
	// What is said of it below, which must not push it off the screen: of the model's
	// reason, or the name of a program or a file, so many characters; and so many files.
	aboutChars, aboutFiles = 300, 8
)

// errTurnOver: a script that runs on asks, and the turn is over. exec is about
// to end, and the script with it.
var errTurnOver = errors.New("the turn is over")

// approve is kcodex exec's kc.Config.Approve.
func (a *execAsker) approve(ctx context.Context, r kc.ApprovalRequest) (kc.ApprovalAnswer, error) {
	none := kc.ApprovalAnswer{}
	done, err := a.takeTerminal(ctx)
	if err != nil {
		return none, err
	}
	defer done()
	defer a.p.mu.hold()()
	if ctx.Err() != nil {
		return none, ctx.Err()
	}
	a.term.discard()
	width := a.term.width()
	may := a.p.approval(r, width, false)
	for {
		a.p.answers(ctx, r, may)
		line, err := a.term.line(ctx)
		switch {
		case ctx.Err() != nil:
			a.p.notAnswered(ctx.Err())
			return none, ctx.Err()
		case errors.Is(err, io.EOF): // Ctrl+D
			fmt.Fprintln(a.p.w)
			return none, errors.New("the terminal's input is at its end, and nobody can answer")
		case err != nil:
			return none, fmt.Errorf("read the answer: %w", err)
		}
		said, view, ok := readAnswer(line, may)
		switch {
		case view:
			may = a.p.approval(r, width, true)
		case ok:
			a.p.decided(said)
			return said, nil
		}
	}
}

// takeTerminal waits until the terminal is free, and has it for one question,
// which holds the turn up: whether a call may run, or what the model asks (Lesson
// 61). Those the model did not wait for stand aside. done gives it back.
func (a *execAsker) takeTerminal(ctx context.Context) (done func(), err error) {
	a.mu.Lock()
	if a.closed || ctx.Err() != nil {
		a.mu.Unlock()
		return nil, context.Canceled // the turn is over: print nothing below its end
	}
	if a.one == nil {
		a.one = make(chan struct{}, 1)
	}
	a.asking.Add(1)
	a.mu.Unlock()
	select {
	case a.one <- struct{}{}:
	case <-ctx.Done():
		a.asking.Done()
		return nil, ctx.Err()
	}
	free := func() { <-a.one; a.asking.Done() }
	a.mu.Lock()
	over := a.posted.over
	a.mu.Unlock()
	switch {
	case over:
		free()
		return nil, errTurnOver
	case !a.term.foreground():
		free()
		return nil, errBackground
	}
	back := a.standAside() // Lesson 62
	return func() { back(); free() }, nil
}

// printLock is what execPrinter prints under: a Mutex that may also be held for as
// long as a person takes. What else there is to print waits then, for the question
// is to be the last thing on the screen until it is answered, and the turn waits,
// if it comes to that, for whoever reads its events. They wait on a channel: with
// a Mutex, a test's clock (synctest) would stand still.
type printLock struct {
	mu   sync.Mutex
	held chan struct{} // closed once it is not any more; nil: it is not
}

func (l *printLock) Lock() {
	for {
		l.mu.Lock()
		held := l.held
		if held == nil {
			return
		}
		l.mu.Unlock()
		<-held
	}
}

func (l *printLock) Unlock() { l.mu.Unlock() }

// hold is Lock, for long; the func it returns is Unlock.
func (l *printLock) hold() (free func()) {
	l.Lock()
	defer l.Unlock()
	l.held = make(chan struct{})
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		close(l.held)
		l.held = nil
	}
}

// mayAnswer are the answers there are, but for y, n and q.
type mayAnswer struct {
	always bool // a
	keep   bool // p: Lesson 116
	view   bool // v
}

// readAnswer is what line says: a letter, or its word, and after n or q what the
// user has to say to it. Anything else is no answer (ok false), Enter alone
// too, and "yes, but not dist": what is not plainly a yes runs nothing.
func readAnswer(line string, may mayAnswer) (said kc.ApprovalAnswer, view, ok bool) {
	head, rest := strings.TrimSpace(line), ""
	if i := strings.IndexFunc(head, unicode.IsSpace); i >= 0 {
		head, rest = head[:i], strings.TrimSpace(head[i:])
	}
	head = strings.ToLower(head)
	switch {
	case rest == "" && (head == "y" || head == "yes"):
		return kc.ApprovalAnswer{Decision: kc.Approved}, false, true
	case rest == "" && head == "a" && may.always:
		return kc.ApprovalAnswer{Decision: kc.ApprovedForSession}, false, true
	case rest == "" && head == "p" && may.keep:
		return kc.ApprovalAnswer{Decision: kc.ApprovedFromNowOn}, false, true
	case rest == "" && head == "v" && may.view:
		return kc.ApprovalAnswer{}, true, false
	}
	switch strings.TrimRight(head, ",.:;，。：；") {
	case "n", "no":
		return kc.ApprovalAnswer{Decision: kc.Denied, Note: rest}, false, true
	case "q", "quit":
		return kc.ApprovalAnswer{Decision: kc.Abort, Note: rest}, false, true
	}
	return kc.ApprovalAnswer{}, false, false
}

// approval shows what the user is asked to agree to: all that will run, to the
// letter, or, unless whole, the start and the end of it, if it is long. It says
// which answers there are: from now on is not to be had for what is not all on
// the screen. p.mu is held for long, here and below.
func (p *execPrinter) approval(r kc.ApprovalRequest, width int, whole bool) mayAnswer {
	lines, chars, title := commandLines, commandChars, ""
	switch r.Kind {
	case approval.Command:
		title = "may this command run?"
	case approval.Keys:
		title = "may this be typed at a program that runs?"
	case approval.Patch:
		lines, chars, title = patchLines, patchChars, "may these changes be made?"
	default:
		title = "may " + inLine(r.Tool) + " be called?"
	}
	fmt.Fprintln(p.w, p.style(title, italic, magenta))
	text, left := strings.TrimSuffix(r.Shown(), "\n"), 0
	marked := approval.Hides(text)
	if r.Kind == approval.Keys && strings.HasSuffix(r.Text, "\n") {
		text += "‹enter›"
	}
	if !whole {
		text, left = approval.Shorten(text, lines, chars)
	}
	p.boxed(text, width, r.Kind == approval.Patch)
	if marked {
		fmt.Fprintln(p.w, p.style("what stands between ‹ and › is there, and a terminal does not show it", yellow))
	}
	more := p.rulesSay(r.Request, whole) + p.origins(r.Request, whole) + p.parts(r.Request, whole)
	if r.Into != "" {
		fmt.Fprintln(p.w, p.style("to: ", dim)+clip(inLine(r.Into), aboutChars))
	}
	if r.Dir != "" {
		where := "in " + clip(inLine(r.Dir), aboutChars)
		if r.Shell != "" {
			where += ", with " + inLine(filepath.Base(r.Shell))
			if r.Login {
				where += " (a login shell)"
			}
		}
		if r.TTY && r.Kind == approval.Command {
			where += ", on a terminal of its own"
		}
		fmt.Fprintln(p.w, p.style(where, dim))
	}
	p.files("outside the directory you work in: %s", r.Outside(), yellow)
	p.shut(r.Request)
	p.beyond(r.Request)
	p.owns(r.Request)
	var runs []string
	for _, f := range r.Runs {
		if !f.Named {
			runs = append(runs, f.Path)
		}
	}
	p.files("it runs what is in %s, which is not shown here", runs, dim)
	if r.Unclear {
		fmt.Fprintln(p.w, p.style(`which file it runs, the command does not plainly say: you are asked each time, there is no "a"`, dim))
	}
	if r.Script != "" {
		fmt.Fprintln(p.w, p.style("a script of the model's makes this call", dim))
	}
	p.files("not what you said yes to before: %s has changed", r.Changed, yellow)
	if r.Reason != "" {
		fmt.Fprintln(p.w, p.style("the model says: ", dim)+clip(inLine(r.Reason), aboutChars))
	}
	p.keeps(r.Request)
	p.shown, p.asked = "", r.CallID
	return mayAnswer{always: left == 0 && len(r.Keys()) > 0, keep: left == 0 && len(r.Keep) > 0, view: left > 0 || more > 0}
}

// shut says which files that are not to be read the command names, or comes by: whoever says yes lets it have
// them, if that is what it does. Lesson 118.
func (p *execPrinter) shut(r approval.Request) {
	home := whereis.Real(cmp.Or(r.Home, r.Dir))
	for i, v := range r.Shut {
		if i == aboutFiles {
			fmt.Fprintln(p.w, p.style(fmt.Sprintf("… and %d more", len(r.Shut)-i), yellow))
			return
		}
		why := " is not to be read, by your permissions (" + inLine(v.Line.String()) + "), and this has to do with it"
		if v.Sure {
			why = " is not to be read, by your permissions: " + inLine(v.Line.String())
		}
		if at := stands(v.Line, r.Dir); at != "" { // Lesson 119: it may be the project's, or the admin's
			why = " is not to be read, and this has to do with it: " + inLine(v.Line.String()) + at
			if v.Sure {
				why = " is not to be read: " + inLine(v.Line.String()) + at
			}
		}
		fmt.Fprintln(p.w, p.style(clip(shortPath(v.Path, home), aboutChars)+clip(why, aboutChars), yellow))
	}
}

// beyond says of a patch's files which of them the permissions do not let be written like the rest, and why:
// that is what a yes is to, besides the change. What is said already is not said again: that a file is outside,
// where everything may only be read, or is kcodex's own. Lesson 118.
func (p *execPrinter) beyond(r approval.Request) {
	home := r.Home
	if home == "" {
		home = r.Dir
	}
	home = whereis.Real(home)
	out, n := r.Outside(), 0
	for _, v := range r.Beyond {
		if slices.Contains(r.Own, v.Path) || v.Line.At == access.Root && slices.Contains(out, v.Path) {
			continue
		}
		if n++; n > aboutFiles {
			fmt.Fprintln(p.w, p.style("… and more of that kind", yellow))
			return
		}
		why := " is there to be read only, by your permissions: " + inLine(v.Line.String())
		if at := stands(v.Line, r.Dir); at != "" { // Lesson 119
			why = " is there to be read only: " + inLine(v.Line.String()) + at
		}
		switch {
		case v.Kept != "":
			why = ": what is in " + v.Kept + " can have other programs run something"
		case v.Names > 1:
			why = fmt.Sprintf(" is one file with %d names: it changes under all of them", v.Names)
		}
		fmt.Fprintln(p.w, p.style(clip(shortPath(v.Path, home), aboutChars)+clip(why, aboutChars), yellow))
	}
}

// files says it of each of the files at, the first few of them.
func (p *execPrinter) files(say string, at []string, color string) {
	for i, f := range at {
		if i == aboutFiles {
			fmt.Fprintln(p.w, p.style(fmt.Sprintf("… and %d more", len(at)-i), color))
			return
		}
		fmt.Fprintln(p.w, p.style(fmt.Sprintf(say, clip(inLine(f), aboutChars)), color))
	}
}

// How much is said of the commands a line is made of, unless all of it is wanted.
const partsShown, partChars, whyChars = 6, 80, 120

// parts says which of the commands of a line it is that the user is asked about, and why:
// the one that deletes may be the eleventh of twelve. The others only look, as far as kcodex
// can tell. more is how many it leaves out, unless whole. Lesson 111.
func (p *execPrinter) parts(r approval.Request, whole bool) (more int) {
	parts, dir := r.Parts, r.Dir
	var asked, ruled []readonly.Part
	said := 0
	for _, part := range parts {
		switch {
		case part.Rule != "": // Lesson 115
			ruled = append(ruled, part)
		case slices.ContainsFunc(r.Rules, func(h execpolicy.Hit) bool { return h.Text == part.Text }) && (part.Why == "" || strings.HasSuffix(part.Why, readonly.NotListed)):
			said++ // it is the rule that it is asked about for: rulesSay has said so
		case part.Why != "":
			asked = append(asked, part)
		}
	}
	why := func(part readonly.Part) string {
		because := inLine(part.Why)
		if cut := clip(because, whyChars); cut != because && !whole {
			because = cut
			more++ // the end of it is to be had too
		}
		return p.style(because, dim)
	}
	if len(parts) == 1 {
		if len(asked) == 1 && !strings.HasSuffix(parts[0].Why, readonly.NotListed) { // the command says as much
			fmt.Fprintln(p.w, p.style("you are asked because ", dim)+why(parts[0]))
			more += p.found(parts[0].Found, dir, whole)
		}
		return more
	}
	before := "asked for "
	for i, part := range asked {
		if !whole && i == partsShown {
			left := len(asked) - i
			fmt.Fprintln(p.w, p.style(fmt.Sprintf("      and %d more", left), dim))
			more += left
			break
		}
		same := i > 0 && len(part.Found) > 0 && slices.EqualFunc(part.Found, asked[i-1].Found, func(a, b gitrepo.Found) bool { return a == b }) // three git commands, one repository
		because := "the same"
		if !same {
			because = why(part)
		}
		fmt.Fprintln(p.w, p.style(before, dim)+p.style(clip(inLine(part.Text), partChars), yellow)+p.style(": ", dim)+because)
		before = "      and "
		if !same {
			more += p.found(part.Found, dir, whole)
		}
	}
	for _, part := range ruled { // it is the rest of the line that the user is asked for
		fmt.Fprintln(p.w, p.style("besides, "+clip(inLine(part.Text), partChars)+", which a rule allows by itself: "+shortPath(part.Rule, r.Home), dim))
	}
	if n := len(parts) - len(asked) - len(ruled) - said; n > 0 {
		fmt.Fprintln(p.w, p.style(fmt.Sprintf("besides, %s", oneOrMore(n, "command that only looks", "commands that only look")), dim))
	}
	return more
}

// found says what else a repository has git start, behind the first, which is why. more is how
// many it leaves out, unless whole. Lesson 112.
func (p *execPrinter) found(found []gitrepo.Found, dir string, whole bool) (more int) {
	for i, f := range found {
		if i == 0 {
			continue
		}
		if i > foundShown && !whole {
			return more + len(found) - i
		}
		said := inLine(readonly.Says(f, dir))
		if cut := clip(said, whyChars); cut != said && !whole {
			said = cut
			more++
		}
		fmt.Fprintln(p.w, p.style("      also: "+said, dim))
	}
	return more
}

const foundShown = 2

func oneOrMore(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}

// inLine is s on one line, with nothing hidden in it.
func inLine(s string) string {
	return strings.ReplaceAll(approval.Show(s), "\n", "‹nl›")
}

// boxed prints text with a bar in front of each line, which nothing in it can
// print: a line that says "> y" in there is not kcodex's. One too long for the
// terminal goes on below, behind another bar, instead of where the terminal
// would have it: at the edge, with none.
func (p *execPrinter) boxed(text string, width int, diff bool) {
	if width < 20 {
		width = 80
	}
	for _, line := range strings.Split(text, "\n") {
		codes := []string{bold}
		if diff {
			codes = nil
			switch {
			case strings.HasPrefix(line, "+"):
				codes = []string{green}
			case strings.HasPrefix(line, "-"):
				codes = []string{red}
			case strings.HasPrefix(line, "***"):
				codes = []string{bold}
			}
		}
		bar := "│ "
		for {
			head := cut(line, width-3)
			fmt.Fprintln(p.w, p.style(bar, dim)+p.style(line[:head], codes...))
			if line = line[head:]; line == "" {
				break
			}
			bar = "┆ "
		}
	}
}

// cut is where in line the first n columns of it end.
func cut(line string, n int) int {
	at := 0
	for i, r := range line {
		if at += columns.Of(r); at > n && i > 0 {
			return i
		}
	}
	return len(line)
}

// answers says how to answer, and how long there is.
func (p *execPrinter) answers(ctx context.Context, r kc.ApprovalRequest, may mayAnswer) {
	keys, between := []string{"y yes"}, " · "
	if may.keep { // three that say yes: how far each goes is to be seen at once
		keys[0], between = "y yes, this once", "\n"
	}
	if may.always {
		switch r.Kind {
		case approval.Command:
			keys = append(keys, "a yes, and each time it is this command, here, until kcodex ends")
		case approval.Patch:
			keys = append(keys, "a yes, and any change to these files until kcodex ends")
		default:
			keys = append(keys, "a yes, and each time until kcodex ends")
		}
	}
	if may.keep {
		keys = append(keys, "p yes, and whatever begins so, in this project, from now on")
	}
	if may.view {
		keys = append(keys, "v show all of it")
	}
	keys = append(keys, "n no (n and a few words: the model reads them) · q no, and stop")
	left := ""
	if d, ok := ctx.Deadline(); ok {
		left = fmt.Sprintf(" (%s left)", time.Until(d).Round(time.Second))
	}
	fmt.Fprintln(p.w, p.style(strings.Join(keys, between)+left, dim))
	fmt.Fprint(p.w, "> ")
}

// decided says how the line was taken.
func (p *execPrinter) decided(a kc.ApprovalAnswer) {
	s := map[kc.ApprovalDecision]string{kc.Approved: "yes", kc.ApprovedForSession: "yes, each time", kc.ApprovedFromNowOn: "yes, from now on", kc.Denied: "no", kc.Abort: "no, stop"}[a.Decision]
	if a.Note != "" {
		s += ": " + oneLine(a.Note)
	}
	fmt.Fprintln(p.w, p.style("→ "+s, cyan))
}

// notAnswered ends the line the user did not: why, err says.
func (p *execPrinter) notAnswered(err error) {
	fmt.Fprintln(p.w)
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(p.w, p.style("no answer in time: it does not run, and the model goes on without", yellow))
	}
}

// refused says that a call did not run. Why, the lines above say, if the user was
// asked. p.mu is held.
func (p *execPrinter) refused(ev kc.ToolRefused) {
	if ev.Stopped {
		return // "turn interrupted" comes next
	}
	if p.asked != ev.Call.CallID {
		if ev.Parent != "" {
			p.made(ev.Call)
		} else {
			p.call(ev.Call)
		}
	}
	p.shown = ""
	fmt.Fprintln(p.w, p.style(" did not run", yellow))
	p.rulesSay(p.unasked[ev.Call.CallID], false) // Lesson 115
	p.origins(p.unasked[ev.Call.CallID], false)  // Lesson 114
}

// width is how many columns the terminal has; 0: it is not known.
func (t *terminal) width() int {
	if f, ok := t.in.(*os.File); ok {
		return tty.Width(f)
	}
	return 0
}
