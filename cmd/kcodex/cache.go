package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
)

// Lesson 77: what the server's prompt cache makes of a session.

const debugCacheUsage = `Usage: kcodex debug cache [-dry] [-dangerously-bypass-approvals-and-sandbox] [-m model] [-e effort] [-p profile] [-c key=value]... PROMPT|/SETTING...

Runs a session as kcodex exec would, here, a turn for each PROMPT, and says of
each request what the server read of it from its prompt cache, what it wrote
there for the next one, and what the input is billed as: as many tokens at the
plain price. If a request does not go on from the one before it, it says where
it stops being the same, and who wrote that.
/SETTING changes a setting before the next turn: "/model NAME", "/effort high",
"/summary auto", "/tier flex".
-dry sends nothing, and needs no key: each turn is one request, with no answer,
and what is said is what the server could have read.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: nobody is asked
about the commands. At a terminal the model has a shell without it, as with
exec, and you are asked. The session is kept nowhere.
`

func runDebugCache(args []string, stdout, stderr io.Writer) int {
	w, code := parseWatch("debug cache", debugCacheUsage, args, stderr)
	if w == nil {
		return code
	}
	p := &cachePrinter{w: stdout}
	err := w.run(&model.Watched{Sent: p.sent, Replied: p.replied}, func() { p.turn++ }, nil, stdout, stderr)
	p.total() // after a turn that failed too: what was sent is billed all the same
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if w.dry {
		fmt.Fprintf(stdout, "%s, none sent\n", plural(p.n, "request"))
	}
	return 0
}

// watch is a session to be run as exec's, here, to look at its requests: what
// debug cache and debug tokens have in common.
type watch struct {
	c          configFlags
	steps      []queueStep // a turn for each prompt; a change of settings
	shell, dry bool
}

// parseWatch reads the command line of the debug command name. nil: it cannot
// be run, or only its usage was asked for, and the exit code.
func parseWatch(name, usage string, args []string, stderr io.Writer) (*watch, int) {
	var w watch
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	fs.BoolVar(&w.dry, "dry", false, "send nothing")
	fs.String("m", "", "model (config key: model)")
	fs.String("e", "", "reasoning effort (config key: model_reasoning_effort)")
	fs.BoolVar(&w.shell, "dangerously-bypass-approvals-and-sandbox", false, "with the tools that run commands and change files")
	fs.BoolVar(&w.shell, "yolo", false, "the same as -dangerously-bypass-approvals-and-sandbox")
	w.c.add(fs)
	if err := fs.Parse(args); err != nil {
		return nil, 2
	}
	w.c.overrides = append(w.c.overrides, flagOverrides(fs, map[string]string{"m": "model", "e": "model_reasoning_effort"})...)
	steps, err := queueSteps(fs.Args(), false)
	for _, st := range steps {
		if st.command != "" {
			err = fmt.Errorf("%q: a command of yours: only prompts and settings", "!"+st.command)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return nil, 2
	}
	if len(steps) == 0 {
		fs.Usage()
		return nil, 2
	}
	w.steps = steps
	return &w, 0
}

// run runs the steps in a session as exec's, whose requests watched sees. turn
// is called before each turn; on, if not nil, with what happens in it. After an
// error nothing is on its way any more.
func (w *watch) run(watched *model.Watched, turn func(), on func(kc.Event), stdout, stderr io.Writer) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	defer watched.Close()
	how := models.OnlineIfUncached
	if w.dry {
		how = models.Offline
	}
	agent, _, err := lookAtExec(w.c, lookAt{shell: w.shell, catalog: how, root: root, live: !w.dry, change: func(ac *kc.Config, stack *config.Stack, cfg config.Values) error {
		watched.Model = ac.Model
		if w.dry {
			watched.Model = &model.Draft{As: ac.Model}
		}
		ac.Model = watched
		return sayAsExec(ac, stack, cfg)
	}}, stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s := agent.Start(ctx)
	defer func() { _ = s.Close() }()
	for _, st := range w.steps {
		if st.change != nil {
			if _, err := s.UpdateSettings(ctx, *st.change); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%s\n\n", st.change)
			continue
		}
		turn()
		if _, err := s.Run(ctx, st.prompt, func(ev kc.Event) {
			if ev, ok := ev.(kc.Warning); ok {
				fmt.Fprintln(stderr, "kcodex: warning:", ev.Message)
			}
			if on != nil {
				on(ev)
			}
		}); err != nil {
			_ = s.Close()
			return err
		}
	}
	return nil
}

// cachePrinter prints a session's requests as the server's cache sees
// them. Its session makes one request at a time.
type cachePrinter struct {
	w     io.Writer
	turn  int
	trail promptcache.Trail
	step  promptcache.Step // the request on its way
	last  codexapi.ResponsesRequest

	n, input, read, written int
	billed                  float64
}

// sent says what the server may have of req.
func (p *cachePrinter) sent(req codexapi.ResponsesRequest) {
	again := ""
	step := p.trail.Next(req)
	if step.N == p.step.N {
		again = ", again" // the reply to it was cut off
	}
	p.step = step
	fmt.Fprintf(p.w, "request %d%s · turn %d · %s\n", step.N, again, p.turn, plural(len(req.Input), "item"))
	if step.N > 1 {
		p.compared(req)
	}
}

// compared says how req differs from the request before it, and what of it
// was sent before all the same.
func (p *cachePrinter) compared(req codexapi.ResponsesRequest) {
	d := p.step.Diff
	for _, st := range d.Settings {
		if !promptcache.Breaks(st.Name) {
			fmt.Fprintf(p.w, "  %s has changed, and it does not matter to the cache\n", st.Name)
		}
	}
	if p.step.Short {
		defer fmt.Fprintf(p.w, "  but that is under %s tokens: too short to be kept\n", thousands(promptcache.MinTokens))
	}
	if !p.step.Broke {
		fmt.Fprintf(p.w, "  request %d, and %s after it: the first %d can be read\n", p.step.N-1,
			plural(len(req.Input)-d.Same, "item"), p.step.Items)
		return
	}
	p.why(req)
	switch {
	case p.step.Items == 0:
		fmt.Fprintln(p.w, "  nothing of it can be read")
	case p.step.Most == 0 && p.step.Items == promptcache.Opening(req.Input):
		fmt.Fprintf(p.w, "  the first %s, before anyone spoke, may be read all the same\n", plural(p.step.Items, "item"))
	default:
		fmt.Fprintf(p.w, "  the first %s can be read all the same, from request %d\n", plural(p.step.Items, "item"), p.step.From)
	}
}

// why says what breaks req off from the request before it.
func (p *cachePrinter) why(req codexapi.ResponsesRequest) {
	d, broke := p.step.Diff, false
	for _, st := range d.Settings {
		if promptcache.Breaks(st.Name) {
			broke = true
			was, is := around(st.Old, st.New)
			fmt.Fprintf(p.w, "  BREAKS: %s is not what it was\n    was: %s\n    is:  %s\n", st.Name, was, is)
		}
	}
	if broke {
		return
	}
	if d.Same == len(req.Input) {
		fmt.Fprintf(p.w, "  BREAKS: item %02d and what came after it are gone\n", d.Same)
		return
	}
	old, item := p.last.Input[d.Same], req.Input[d.Same]
	was, is := around(jsonLine(old), jsonLine(item))
	fmt.Fprintf(p.w, "  BREAKS at item %02d (%s)\n    was: %s\n    is:  %s\n", d.Same, whose(item), was, is)
}

// replied says what the server made of req, and the model.
func (p *cachePrinter) replied(req codexapi.ResponsesRequest, reply *codexapi.Response) {
	u := reply.Usage
	p.trail.Replied(req, u)
	p.last = req
	p.n++
	if u != nil {
		p.bill(req, u)
	}
	p.said(reply)
}

// bill says what the server billed req as.
func (p *cachePrinter) bill(req codexapi.ResponsesRequest, u *codexapi.Usage) {
	ttl := ""
	if o := req.PromptCacheOptions; o != nil {
		ttl = o.TTL
	}
	read, written := u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens
	billed := promptcache.RatesOf(req.Model, ttl).Billed(u)
	p.input, p.read, p.written, p.billed = p.input+u.InputTokens, p.read+read, p.written+written, p.billed+billed
	fmt.Fprintf(p.w, "  input %s = read %s + written %s + neither %s, billed as %s\n", thousands(u.InputTokens), thousands(read),
		thousands(written), thousands(u.InputTokens-read-written), thousands(int(billed+0.5)))
	switch p.step.Judge(u) {
	case promptcache.Less:
		fmt.Fprintln(p.w, "  LESS than it could have read: not for what the request says. It may have gone to another machine, or come too late")
	case promptcache.More:
		fmt.Fprintln(p.w, "  more than this session sent before: another one began the same")
	}
}

// said says what the model did with the request. It is not left to the
// session's events: the next request may be on its way before they come.
func (p *cachePrinter) said(reply *codexapi.Response) {
	calls := map[string]int{}
	var names []string
	for _, it := range reply.ToolCalls() {
		if calls[it.Name]++; calls[it.Name] == 1 {
			names = append(names, it.Name)
		}
	}
	for i, name := range names {
		if n := calls[name]; n > 1 {
			names[i] = fmt.Sprintf("%s ×%d", name, n)
		}
	}
	switch {
	case len(names) > 0:
		fmt.Fprintf(p.w, "  the model calls %s\n", strings.Join(names, ", "))
	case reply.Usage != nil:
		fmt.Fprintf(p.w, "  the model answers, %s tokens\n", thousands(reply.Usage.OutputTokens))
	}
	fmt.Fprintln(p.w)
}

// total sums up what was billed, if anything was.
func (p *cachePrinter) total() {
	if p.input == 0 {
		return
	}
	fmt.Fprintf(p.w, "%s: input %s, read %s (%d%%), written %s; billed as %s, %d%% of the plain price\n", plural(p.n, "request"),
		thousands(p.input), thousands(p.read), percent(float64(p.read), p.input), thousands(p.written), thousands(int(p.billed+0.5)), percent(p.billed, p.input))
}

func percent(part float64, all int) int { return int(100*part/float64(all) + 0.5) }

// whose says who wrote an item that is in the input of any request.
func whose(it codexapi.Item) string {
	switch {
	case it.Type == "message" && it.Role == "assistant", strings.HasSuffix(it.Type, "_call"), it.Type == "reasoning":
		return "the model's"
	case strings.HasSuffix(it.Type, "_output"):
		return "a tool's output"
	}
	return writtenBy(it)
}

func jsonLine(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // a person reads it
	if err := enc.Encode(v); err != nil {
		return err.Error()
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// aroundWidth is how much of a text around shows on either side of the
// place where it changes, in bytes or a little less.
const aroundWidth = 44

// around are a and b where they stop being the same: a little of what
// comes before, and of what comes after.
func around(a, b string) (string, string) {
	at := 0
	for at < len(a) && at < len(b) && a[at] == b[at] {
		at++
	}
	return clipAt(a, at), clipAt(b, at)
}

func clipAt(s string, at int) string {
	if s == "" {
		return "(left out)"
	}
	from, to := max(0, at-aroundWidth), min(len(s), at+aroundWidth)
	for from > 0 && !utf8.RuneStart(s[from]) {
		from--
	}
	for to < len(s) && !utf8.RuneStart(s[to]) {
		to--
	}
	out := s[from:to]
	if from > 0 {
		out = "…" + out
	}
	if to < len(s) {
		out += "…"
	}
	return out
}
