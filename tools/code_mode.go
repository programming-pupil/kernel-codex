package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/manual"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/wash"
)

// Lesson 70: code mode. The model writes a script that calls the other
// tools, all in one call of its own, and reads what the script shows.

// CodeModeName is the name of the tool that runs scripts. Codex's
// (PUBLIC_TOOL_NAME, code-mode-protocol/src/lib.rs): its models were
// trained to write a script when they see it.
const CodeModeName = manual.Exec

// CodeMode is exec: it runs a script of the model's, in JavaScript, whose
// calls of the turn's other tools go through the engine (Turn.Nested), as
// the model's own do. It is a custom tool, for a program is text already;
// for a model or an API that takes none, a function with one argument.
//
// It runs alone among the calls of a reply: a script whose calls the model
// means to come after another's would not wait for them. Stopped with the
// turn, it says itself how far it got.
//
// With CodeModeWait beside it, it does not wait for longer than the script
// asks for, ten seconds if it does not say: the script then runs on.
func CodeMode() Tool { return FinishOnCancel(Free(codeMode{})) }

type codeMode struct{}

func (codeMode) MakesCalls() bool { return true }

// codeModeDescription says first when to write a script, and when not to.
// The tools a script finds come after it (ForScripts).
const codeModeDescription = `Runs a script you write, in JavaScript, which calls your other tools. Use it when a job takes many calls, or when you need only part of what they return: go through a list, filter, compare, add up, feed one result into the next call. The script does it all in one go, and you read only what it shows. For a single call, or when you must read one result to know what to do next, call the tool itself.

` + howScripts + `

What it can call, and what each gives:
`

// howScripts is what there is to know to write one.
const howScripts = `The script is the body of an async function: write it as it is, no JSON or code fence around it.
- await tools.NAME(args) makes a call and gives its result. args is the object the tool itself takes. Several at once: await Promise.all(items.map(x => tools.NAME({...}))).
- A call that fails throws an Error that says why; catch it to go on without it. A command that exits with a code other than 0 has not failed: look at its exit_code.
- text(value) shows you a value: a string as it is, anything else as JSON. image(result) shows you a picture. What the script returns is shown too. You see nothing else, so show what you need: totals, the odd ones out, not every item.
- exit() ends the script. Its variables are gone then. store(key, value) keeps a value for later scripts, anything JSON can hold; load(key) gives it back, or undefined. Store what took many calls to get and may be asked about again: a later script loads it, and you need not read it or fetch it twice.
- setTimeout(f, ms) and clearTimeout(id) are there. To wait: await new Promise(done => setTimeout(done, 1000)).
- There is no import, require, console, fetch or file: what a script needs, it gets from tools.`

// As the function, the script is one string in the arguments' JSON: every
// line end and quote in it escaped.
var (
	codeModeSpec = codexapi.Tool{
		Type: "function", Name: CodeModeName, Strict: false, Description: codeModeDescription,
		Parameters: json.RawMessage(`{"type":"object","properties":{"code":{"type":"string","description":"The script."}},"required":["code"],"additionalProperties":false}`),
		Freeform:   &codeModeFreeform,
	}
	codeModeFreeform = codexapi.Tool{Type: "custom", Name: CodeModeName, Description: codeModeDescription}
)

func (codeMode) Spec() codexapi.Tool { return codeModeSpec }

// isCodeMode says whether t is exec, and ours: a program may have a tool of
// that name.
func isCodeMode(t codexapi.Tool) bool {
	return t.Name == CodeModeName && strings.Contains(t.Description, codeModeDescription)
}

// ForScripts is ts, the tools of a request, with exec's description ending
// in what a script finds: a line for each of ts it may call. later are the
// tools the model has to look for (tool_search): a script may call those
// too, under the names scriptNames gives them, once the model has found
// them and knows what they take. With nothing to call, exec is left out. ts
// is the caller's own, and is changed.
func ForScripts(ts, later []codexapi.Tool) []codexapi.Tool {
	i := slices.IndexFunc(ts, isCodeMode)
	if i < 0 {
		return ts
	}
	fns := scriptable(ts, later)
	if len(fns) == 0 {
		return WithoutScripts(ts)
	}
	var b strings.Builder
	for _, f := range fns {
		if f.later || f.fn.Type == codexapi.ToolSearchTool {
			continue
		}
		in, out := "args", "string"
		if f.fn.Type == "custom" {
			in = "string"
		}
		if len(f.fn.OutputSchema) > 0 {
			out = codemode.Type(f.fn.OutputSchema)
		}
		fmt.Fprintf(&b, "- tools.%s(%s): %s\n", f.name, in, out)
	}
	if len(later) > 0 {
		b.WriteString("- the tools tool_search finds, too: shop.get_order is tools.shop__get_order\n")
	}
	if slices.ContainsFunc(ts, isWait) {
		b.WriteString("\nWhat takes long:\n" + howYields)
	}
	ts[i].Description += strings.TrimSuffix(b.String(), "\n")
	return ts
}

// scriptFn is a tool as a script has it.
type scriptFn struct {
	name      string // tools.name
	namespace string
	about     string // what the namespace says of itself
	fn        codexapi.Tool
	later     bool // the model was not given it
}

// scriptable are the tools of ts and later that a script may call, with
// their names there. Not among them:
//
//   - exec, a script in a script, and wait, which would wait for itself;
//   - what the server runs: a script cannot make those calls;
//   - questions to the user and clock.sleep: a turn that waits for someone,
//     or for time to pass, should be seen to. Codex keeps them to the model
//     as well (ToolExposure::DirectModelOnly);
//   - what says so of itself (DirectOnly, Lesson 71).
//
// tool_search is, since lesson 71, if there is anything to find: last, so
// that a tool of the same name keeps it. What it gives a script is its own
// (searched).
func scriptable(ts, later []codexapi.Tool) []scriptFn {
	var fns, search []scriptFn
	for i, t := range slices.Concat(ts, later) {
		ns, in := codexapi.Tool{}, []codexapi.Tool{t}
		if t.Type == "namespace" {
			ns, in = t, t.Tools
		}
		for _, fn := range in {
			f := scriptFn{namespace: ns.Name, about: ns.Description, fn: fn, later: i >= len(ts)}
			if fn.Type == codexapi.ToolSearchTool {
				search = []scriptFn{f}
			} else if forScripts(ns.Name, fn) {
				fns = append(fns, f)
			}
		}
	}
	if len(later) > 0 {
		fns = append(fns, search...)
	}
	names := make([]string, len(fns))
	for i, f := range fns {
		names[i] = codexapi.QualifiedName(f.namespace, f.fn.Name)
	}
	for i, name := range codemode.Names(names) {
		fns[i].name = name
	}
	return fns
}

// forScripts says whether a script may call t, a tool in namespace, "" for
// none (scriptable). tool_search is another matter.
func forScripts(namespace string, t codexapi.Tool) bool {
	switch {
	case isCodeMode(t), isWait(t), t.Hosted(), t.DirectOnly:
		return false
	case namespace == "" && (t.Name == requestUserInputSpec.Name || t.Name == ask.AsyncTool):
		return false
	}
	return namespace != clockNamespace || t.Name != sleepSpec.Name
}

func (t codeMode) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.String(), err
}

func (codeMode) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	source := call.Input
	if !call.Freeform {
		var args struct{ Code string }
		if err := decodeArguments(call.Arguments, &args); err != nil {
			return codexapi.Result{}, err
		}
		source = args.Code
	}
	if call.Turn.Nested == nil {
		return codexapi.Result{}, errors.New("a script cannot call tools here: the turn is not a session's")
	}
	asked, err := codemode.ReadPragma(source) // Lesson 72
	if err != nil {
		return codexapi.Result{}, err
	}
	s := codemode.Script{Source: source}
	fns := scriptable(call.Turn.Scriptable, call.Turn.Deferred)
	for _, f := range fns {
		s.Tools = append(s.Tools, codemode.Tool{Name: f.name, Text: f.fn.Type == "custom",
			Call: func(ctx context.Context, input string) func() codemode.Reply {
				return f.call(ctx, call.Turn, input, fns)
			},
			Doc: func() string { return f.doc(maxDoc) }})
	}
	w := call.Turn.whole(source) // Lesson 92
	if w.log != nil {
		s.Log = w.log
	}
	s.Wash = call.Turn.Wash // Lesson 93
	if call.Turn.yields() { // Lesson 72
		c, err := call.Turn.Cells.start(call.Turn.Outlive(ctx), s, w, call, missing(source, fns))
		if err != nil {
			return codexapi.Result{}, err
		}
		return call.Turn.look(ctx, c, waitFor(asked.YieldTimeMS, minYield), asked.MaxOutputTokens)
	}
	if call.Turn.Cells != nil {
		s.Store, s.Host = &call.Turn.Cells.store, call.Turn.Cells.host // Lesson 73, 74
	}
	start := time.Now()
	out := codemode.Run(ctx, s)
	w.log.Close()
	defer w.log.Drop()
	r := told(out, time.Since(start), missing(source, fns), call.Turn.Cells.kept(out)).saved(w).result(call.Turn.Truncation, asked.MaxOutputTokens)
	if out.Err != nil {
		return codexapi.Result{}, &Failure{r}
	}
	return r, nil
}

// call makes a call for a script, which has the tools fns.
func (f scriptFn) call(ctx context.Context, turn Turn, input string, fns []scriptFn) func() codemode.Reply {
	it := codexapi.Item{Type: "function_call", Namespace: f.namespace, Name: f.fn.Name, Arguments: input}
	switch f.fn.Type {
	case "custom":
		it.Type, it.Arguments, it.Input = "custom_tool_call", "", input
	case codexapi.ToolSearchTool:
		it.Type, it.Name, it.Execution = "tool_search_call", "", "client"
	}
	wait, err := turn.Nested(context.WithValue(ctx, scriptKey{}, true), it)
	if err != nil {
		return func() codemode.Reply { return codemode.Reply{Text: err.Error(), Failed: true} }
	}
	return func() codemode.Reply {
		r, ok := wait()
		if ok && it.Type == "tool_search_call" {
			r.Data = found(r, fns)
		}
		return f.reply(r, ok)
	}
}

// reply is a call's result as the script gets it: a value if the tool has
// data for it (codexapi.Result.Data) or its output is JSON and it says so
// (OutputSchema); a picture as something image() takes; else the text the
// model would have read.
func (f scriptFn) reply(r codexapi.Result, ok bool) codemode.Reply {
	if !ok {
		return codemode.Reply{Text: strings.TrimPrefix(r.String(), "error: "), Failed: true}
	}
	data := r.Data
	if data == nil && r.HasImage() {
		data = pictures(r)
	}
	if data != nil {
		if b, err := json.Marshal(data); err == nil {
			return codemode.Reply{Data: b}
		}
	}
	if len(f.fn.OutputSchema) > 0 && json.Valid([]byte(r.Text)) {
		return codemode.Reply{Data: json.RawMessage(r.Text)}
	}
	return codemode.Reply{Text: r.String()}
}

// pictured is a result with pictures in it, for a script: one picture is
// image_url, as with Codex, several are images.
type pictured struct {
	ImageURL string      `json:"image_url,omitempty"`
	Images   []pictureOf `json:"images,omitempty"`
	Text     string      `json:"text,omitempty"`
}

type pictureOf struct {
	ImageURL string `json:"image_url"`
}

// pictureSchema is that of a result with one picture.
const pictureSchema = `{"type":"object","properties":{` +
	`"image_url":{"type":"string","description":"the picture: for image()"},"text":{"type":"string"}},"required":["image_url"]}`

func pictures(r codexapi.Result) pictured {
	var p pictured
	var text []string
	for _, part := range r.Parts {
		if part.Type == "input_image" {
			p.Images = append(p.Images, pictureOf{part.ImageURL})
		} else {
			text = append(text, part.Text)
		}
	}
	p.Text = strings.Join(text, "\n")
	if len(p.Images) == 1 {
		p.ImageURL, p.Images = p.Images[0].ImageURL, nil
	}
	return p
}

// Failure is an error whose words the model is to read as they are, not
// after "error: ": a Registry gives its Result for the call's, and says that
// the call failed.
type Failure struct{ Result codexapi.Result }

func (f *Failure) Error() string { return f.Result.String() }

// told is what the model reads of a script: how it went, what it showed,
// and what it cannot know from that: calls that failed, calls the script did
// not wait for, errors it did not look at. The first three lines are Codex's
// (core/src/tools/code_mode/output.rs).
//
// noSuch says which tools the script called that there are none of, and kept
// what it stored (Cells.kept).
func told(out codemode.Outcome, took time.Duration, noSuch, kept string) *report {
	stopped := true
	status := "Script completed"
	switch {
	case errors.Is(out.Err, errTerminated): // Lesson 72
		status = "Script terminated"
	case errors.Is(out.Err, context.Canceled) || errors.Is(out.Err, context.DeadlineExceeded):
		status = "Script aborted by user"
	case out.Err != nil:
		status, stopped = "Script failed", false
	default:
		stopped = false
	}
	r := newReport(status, took, out)
	say := r.say
	if out.Err != nil && !stopped {
		say("Script error:\n" + clip(out.Err.Error(), 4000))
	}
	say(noSuch)
	if made := calls(out.Calls); out.Err != nil && made != "" {
		say("Calls it had made, which are not undone: " + made)
	}
	if late := late(out.Calls); late != "" {
		if stopped {
			say("Calls still running then:\n" + late)
		} else {
			say("The script ended without waiting for these calls (await them); they ran to their end:\n" + late)
		}
	}
	if out.Err == nil && len(out.Unseen) == 0 {
		say(caught(out.Calls))
	}
	if len(out.Unseen) > 0 {
		say("Errors the script did not look at:\n- " + clip(strings.Join(out.Unseen, "\n- "), 4000))
	}
	say(kept)
	if r.empty() {
		say("(The script showed nothing: text(value) shows you a value.)")
	}
	return r
}

// report is an answer of exec or wait in the making: how it went, what the
// script showed, and what else there is to say, a line or a few each.
type report struct {
	status string
	shown  []codexapi.ContentPart
	notes  []string
	// whole has all that was shown; more says that the script runs on. omitted,
	// if not "", is the one of the notes that says that there was more than is in
	// shown. Lesson 92.
	whole   whole
	more    bool
	omitted string
	// washed says that shown is not what the script showed, to the byte. Lesson 93.
	washed bool
}

// saved says that w has all that was shown.
func (r *report) saved(w whole) *report {
	r.whole = w
	return r
}

// whole is where all goes that a script shows: log, if it is saved, for the
// model to read the way reader says; or it is not, because the script reads a
// saved output itself. Lesson 92.
type whole struct {
	log    *spill.File
	reader spill.Reader
	again  bool
}

// whole is that of a script about to run.
func (turn Turn) whole(source string) whole {
	if turn.Outputs.Named(source) {
		return whole{again: turn.Reader != ""}
	}
	return whole{log: turn.log(), reader: turn.Reader}
}

// note tells the model where all of it is; more: the script runs on; washed: what
// the model gets of it is (Lesson 93).
func (w whole) note(more, washed bool, cut *codexapi.Cut) string {
	switch {
	case w.again:
		return spill.NotAgain
	case w.log == nil || w.reader == "":
		return ""
	}
	k := w.log.Keep()
	k.On(cut)
	return k.Note(spill.Part{More: more, Washed: washed}, w.reader)
}

func newReport(status string, took time.Duration, out codemode.Outcome) *report {
	r := &report{status: fmt.Sprintf("%s\nWall time %.1f seconds\nOutput:", status, took.Seconds()), shown: joined(out.Shown), washed: out.Washed}
	if out.Colored && len(r.shown) > 0 { // Lesson 93
		r.say(wash.InColor)
	}
	if out.Omitted > 0 {
		r.omitted = fmt.Sprintf("(%d bytes in the middle of what was shown are left out, too many to keep: show less.)", out.Omitted)
		r.say(r.omitted)
	}
	if out.Quiet > 0 { // Lesson 73
		r.say(fmt.Sprintf("(notify() reaches you at once twenty times a script; %d more are above, like text().)", out.Quiet))
	}
	if out.Unkept > 0 {
		r.say(fmt.Sprintf("(%d more pictures were shown, too many to keep: show fewer.)", out.Unkept))
	}
	return r
}

// joined is shown with the texts that follow each other made one, a line each,
// and without those that say nothing.
func joined(shown []codexapi.ContentPart) []codexapi.ContentPart {
	var parts []codexapi.ContentPart
	for _, p := range shown {
		if n := len(parts); n > 0 && p.Type == "input_text" && parts[n-1].Type == "input_text" {
			parts[n-1].Text += "\n" + p.Text
		} else {
			parts = append(parts, p)
		}
	}
	return slices.DeleteFunc(parts, func(p codexapi.ContentPart) bool { return p.Type == "input_text" && p.Text == "" })
}

func (r *report) say(text string) {
	if text != "" {
		r.notes = append(r.notes, text)
	}
}

// empty says that there is nothing to say yet but how it went.
func (r *report) empty() bool { return len(r.shown) == 0 && len(r.notes) == 0 }

// result is the answer to a model that keeps policy of a tool's output, and
// asked for maxTokens (nil: it did not say).
//
// All of it goes through one gate as it goes into the history (Lesson 91), so
// it is made to fit there: what was shown is cut to what was asked for, and
// shorter if the notes need the room. They are what the script itself does not
// tell, that it failed, and why: they stay, whatever was asked for, and take
// half of what the model keeps at most.
//
// If it gets a part of what was shown, the last line says where all of it is.
// Lesson 92.
func (r *report) result(policy excerpt.Limit, maxTokens *uint) codexapi.Result {
	policy = excerpt.Set(policy)
	half := policy
	half.Limit /= 2
	notes := excerpt.Middle(strings.Join(r.notes, "\n"), half)

	parts := []codexapi.ContentPart{codexapi.TextPart(r.status)}
	add := func(p codexapi.ContentPart) {
		if last := &parts[len(parts)-1]; p.Type == "input_text" && last.Type == "input_text" {
			last.Text += "\n" + p.Text
		} else {
			parts = append(parts, p)
		}
	}
	shown, cut := excerpt.Parts(r.shown, excerpt.Room(atMost(policy, maxTokens), policy, r.status, notes))
	if cut.Of > 0 || r.omitted != "" {
		var where codexapi.Cut
		if note := r.whole.note(r.more, r.washed, &where); note != "" {
			if where.File != "" { // what was too much to keep is there
				notes = strings.TrimPrefix(strings.Replace(notes, r.omitted, "", 1), "\n")
			}
			notes = strings.TrimPrefix(notes+"\n"+note, "\n")
			shown, cut = excerpt.Parts(r.shown, excerpt.Room(atMost(policy, maxTokens), policy, r.status, notes))
		}
		cut.File, cut.NotSaved = where.File, where.NotSaved
	}
	for _, p := range shown {
		add(p)
	}
	if notes != "" {
		add(codexapi.TextPart(notes))
	}
	if len(parts) == 1 {
		return codexapi.Result{Text: parts[0].Text, Cut: cut}
	}
	return codexapi.Result{Parts: parts, Cut: cut}
}

// calls says how many calls of which tools there were, and how many failed:
// "get_order ×6 (1 failed), add_note".
func calls(made []codemode.Called) string {
	type count struct {
		name      string
		n, failed int
	}
	var counts []count
	for _, c := range made {
		i := slices.IndexFunc(counts, func(k count) bool { return k.name == c.Name })
		if i < 0 {
			i, counts = len(counts), append(counts, count{name: c.Name})
		}
		counts[i].n++
		if c.Failed {
			counts[i].failed++
		}
	}
	var said []string
	for _, k := range counts {
		s := k.name
		if k.n > 1 {
			s += fmt.Sprintf(" ×%d", k.n)
		}
		if k.failed > 0 {
			s += fmt.Sprintf(" (%d failed)", k.failed)
		}
		said = append(said, s)
	}
	return strings.Join(said, ", ")
}

// caught says that calls failed and the script went on, "" if none did. A
// script that catches an error and does not say so gives a wrong answer
// that looks right: a total over eighteen orders of twenty. gpt-6-luna wrote
// such a one the first time it was asked. Codex says nothing here.
func caught(made []codemode.Called) string {
	failed, first := 0, ""
	for _, c := range made {
		if c.Failed && !c.Late {
			if failed++; failed == 1 {
				first = c.Name + ": " + clip(c.Text, 500)
			}
		}
	}
	if failed == 0 {
		return ""
	}
	return fmt.Sprintf("%d of its %d calls failed, and the script went on without. The first: %s", failed, len(made), first)
}

// late are the calls the script did not see the end of, and what the tool
// said: the first few, a line for each, or for all that ended the same. A
// script that is stopped leaves forty at a time (Lesson 72).
func late(made []codemode.Called) string {
	const most = 10
	type end struct {
		name, text string
		failed     bool
	}
	var ends []end
	n := map[end]int{}
	for _, c := range made {
		if !c.Late {
			continue
		}
		e := end{c.Name, c.Text, c.Failed}
		if n[e]++; n[e] == 1 {
			ends = append(ends, e)
		}
	}
	var said []string
	more := 0
	for i, e := range ends {
		if i >= most {
			more += n[e]
			continue
		}
		s := "- " + e.name
		if n[e] > 1 {
			s += fmt.Sprintf(" ×%d", n[e])
		}
		if e.failed {
			s += " failed"
		}
		said = append(said, s+": "+strings.ReplaceAll(clip(cmp.Or(e.text, "no output"), 500), "\n", "\n  "))
	}
	if more > 0 {
		said = append(said, fmt.Sprintf("- and %d more", more))
	}
	return strings.Join(said, "\n")
}

// clip is the first n bytes of s.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
