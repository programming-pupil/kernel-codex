package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 9: kcodex debug queue shows a session from the client's side:
// what goes into the submission queue, what the loop answers, and every
// event that comes out of the event queue, with the id it carries.
//
// Lesson 11: -x interrupt submits Interrupt once the first prompt or
// command has started.
//
// Lesson 12: -x steer steers the prompts after the first into its turn,
// once its first request is out.
//
// Lesson 23: an argument that starts with "/" changes a setting; -with
// sends it with the prompt after it; -allow says which models it may pick.
//
// Lesson 24: -catalog has each turn decide what its requests send by the
// model's entry in the built-in catalog: the default effort, the summary,
// the tier, and configuration_update items for a change of effort. Each
// request then says what it asks for, each reply what the server used,
// how much of the input it found in its cache and how many tokens it
// reasoned for. /summary and /tier
// change the other two settings.
//
// Lesson 52: -x beside submits the commands right after the first prompt
// once its first request is out: they run beside its turn.

// runDebugQueue runs one turn per prompt, one after another, in one
// session, then shuts it down. A prompt that starts with "!" is a command
// the user runs, without the model; one that starts with "/" changes a
// setting (Lesson 23): "/model gpt-5.5", "/effort low", "/effort" (none),
// "/approval never", "/cwd DIR", "/cwd" (the process's), "/summary auto",
// "/summary" (none), "/tier fast", "/tier" (none). The changes in a
// row go in one UpdateSettings, or, with -with, with the prompt after
// them (StartTurnWith, StartOrSteerWith). -x busy submits each prompt,
// not command, a second time while its turn is running. -x interrupt
// submits Interrupt once the first prompt or command has started: its
// first request is out, or the command is running. -x steer submits the
// first prompt with StartOrSteer, and the others after it, with
// StartOrSteer too, once its first request is out: they go into its turn;
// a change among them is submitted right then, while the turn runs. -x
// beside submits the commands right after the first prompt once its first
// request is out, and goes on once the turn and they are over.
func runDebugQueue(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug queue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "medium", "reasoning effort; with -catalog, the model's default if left out")
	catalog := fs.Bool("catalog", false, "decide what each request sends by the model's entry in the built-in catalog")
	experiment := fs.String("x", "", "busy: submit each prompt again while its turn is running; "+
		"interrupt: interrupt the first prompt or command once it has started; "+
		"steer: steer the prompts after the first into its turn; "+
		"beside: run the commands right after the first prompt beside its turn")
	with := fs.Bool("with", false, "a change of settings goes with the prompt after it")
	allow := fs.String("allow", "", "the models a change of settings may pick, comma-separated; any if empty")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *experiment {
	case "", "busy", "interrupt", "steer", "beside":
	default:
		fmt.Fprintf(stderr, "kcodex: unknown experiment %q\n", *experiment)
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	steps, err := queueSteps(fs.Args(), *with)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	var steerIn []queueStep // with -x steer: what goes into the first prompt's turn
	if *experiment == "steer" {
		if steps[0].prompt == "" {
			fmt.Fprintln(stderr, "kcodex: -x steer starts with a prompt")
			return 2
		}
		for _, st := range steps {
			if st.command != "" {
				fmt.Fprintln(stderr, "kcodex: -x steer takes prompts, not commands")
				return 2
			}
		}
		steps, steerIn = steps[:1], steps[1:]
	}
	var besides []queueStep // with -x beside: what runs beside the first prompt's turn
	if *experiment == "beside" {
		n := 1
		for n < len(steps) && steps[n].command != "" {
			n++
		}
		if steps[0].prompt == "" || n == 1 {
			fmt.Fprintln(stderr, "kcodex: -x beside starts with a prompt, then a command")
			return 2
		}
		besides = steps[1:n]
		steps = append(steps[:1:1], steps[n:]...)
	}
	m, err := connect(nil)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	root, err := os.OpenRoot(".") // the tools work below the working directory
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	reg := builtinTools(root)
	cfg := session.Config{
		Engine: engine.Config{
			Model:            m,
			ModelName:        *name,
			Reasoning:        &codexapi.Reasoning{Effort: *effort},
			Tools:            reg.Specs(),
			RunCall:          reg.RunCall,
			FinishesOnCancel: reg.FinishesOnCancel, // Lesson 49
		},
		Instructions: turnInstructions,
	}
	if *catalog {
		c := models.BundledCatalog()
		cfg.Lookup = func(name string) models.Info { return c.Lookup(name, models.Bundled) }
		if !flagSet(fs, "e") {
			cfg.Engine.Reasoning = nil // the model's default
		}
	}
	if *allow != "" {
		models := strings.Split(*allow, ",")
		cfg.Check = func(st session.Settings) error {
			if !slices.Contains(models, st.Model) {
				return fmt.Errorf("model %q is not allowed (-allow %s)", st.Model, *allow)
			}
			return nil
		}
	}
	sess := session.Start(ctx, cfg)
	q := &queuePrinter{w: stdout, since: since(time.Now()), shells: map[string]bool{}, catalog: *catalog}
	q.settings = *catalog || slices.ContainsFunc(append(steps, steerIn...), queueStep.changes)
	// The first event comes before any submission: the session is up.
	// Codex's ThreadManager reads it first too.
	if err := q.readUntil(ctx, sess, func(session.Event) bool { return true }); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	interrupt := *experiment == "interrupt" // the first prompt or command only
	for _, step := range steps {
		switch {
		case step.change != nil:
			// No turn runs: SettingsApplied is the next event.
			if q.update(ctx, sess, *step.change) {
				if err := q.readUntil(ctx, sess, func(ev session.Event) bool {
					_, ok := ev.Msg.(session.SettingsApplied)
					return ok
				}); err != nil {
					fmt.Fprintln(stderr, "kcodex:", err)
					return 1
				}
			}
			continue
		case step.command != "":
			if err := q.runCommand(ctx, sess, step.command, interrupt); err != nil {
				fmt.Fprintln(stderr, "kcodex:", err)
				return 1
			}
			interrupt = false
			continue
		}
		prompt := step.prompt
		var start session.TurnStart
		switch {
		case *experiment == "steer" && !step.with.IsZero():
			q.submit("StartOrSteerWith %q, %s", prompt, step.with)
			start, err = sess.StartOrSteerWith(ctx, prompt, step.with)
		case *experiment == "steer":
			q.submit("StartOrSteer %q", prompt)
			start, err = sess.StartOrSteer(ctx, prompt)
		case !step.with.IsZero():
			q.submit("StartTurnWith %q, %s", prompt, step.with)
			start, err = sess.StartTurnWith(ctx, prompt, step.with)
		default:
			q.submit("StartTurn %q", prompt)
			start, err = sess.StartTurn(ctx, prompt)
		}
		if errors.Is(err, session.ErrSettings) {
			q.line("←", "reply: "+err.Error())
			continue
		}
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		q.reply(start)
		if *experiment == "busy" {
			q.submit("StartTurn %q, again, while turn %s runs", prompt, start.TurnID)
			again, err := sess.StartTurn(ctx, prompt)
			if err != nil {
				fmt.Fprintln(stderr, "kcodex:", err)
				return 1
			}
			q.reply(again)
		}
		if start.NotStarted != "" {
			continue
		}
		turns := map[string]bool{start.TurnID: true} // the turns to read to the end
		commands := map[string]bool{}                // the commands beside them, by submission
		if err := q.readUntil(ctx, sess, func(ev session.Event) bool {
			if done, ok := ev.Msg.(session.ShellDone); ok && commands[done.Submission] {
				delete(commands, done.Submission) // it may come after its turn's last event
				return len(turns) == 0 && len(commands) == 0
			}
			if !turns[ev.ID] {
				return false
			}
			switch m := ev.Msg.(type) {
			case session.TurnEvent:
				if _, sent := m.Event.(engine.RequestSent); sent && interrupt {
					q.interrupt(ctx, sess)
					interrupt = false
				}
				if _, sent := m.Event.(engine.RequestSent); sent && len(steerIn) > 0 {
					for _, id := range q.steer(ctx, sess, steerIn) {
						turns[id] = true
					}
					steerIn = nil
				}
				if _, sent := m.Event.(engine.RequestSent); sent && len(besides) > 0 {
					for _, id := range q.beside(ctx, sess, besides) {
						commands[id] = true
					}
					besides = nil
				}
			case session.TurnComplete, session.TurnAborted:
				delete(turns, ev.ID)
				return len(turns) == 0 && len(commands) == 0
			}
			return false
		}); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		interrupt = false
	}
	id, err := sess.Submit(ctx, session.Shutdown{})
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	q.submit("Shutdown, id %s", id)
	if err := q.readUntil(ctx, sess, func(session.Event) bool { return false }); !errors.Is(err, session.ErrClosed) {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	q.line("←", "NextEvent: "+session.ErrClosed.Error())
	return 0
}

// queueStep is one thing debug queue submits: a prompt, a command the user
// runs, or a change of settings on its own.
type queueStep struct {
	prompt  string
	command string
	change  *session.SettingsUpdate
	// with is the change that goes with the prompt (-with).
	with session.SettingsUpdate
}

// changes reports whether the step changes a setting.
func (st queueStep) changes() bool { return st.change != nil || !st.with.IsZero() }

// queueSteps makes steps of debug queue's arguments. The changes of
// settings in a row make one; with with, it goes with the prompt after
// it, and needs one.
func queueSteps(args []string, with bool) ([]queueStep, error) {
	var steps []queueStep
	var change session.SettingsUpdate
	for _, arg := range args {
		if strings.HasPrefix(arg, "/") {
			if err := addSetting(&change, arg); err != nil {
				return nil, err
			}
			continue
		}
		step := queueStep{prompt: arg}
		if command, ok := strings.CutPrefix(arg, "!"); ok {
			step = queueStep{command: strings.TrimSpace(command)}
		}
		if !change.IsZero() {
			switch {
			case with && step.command != "":
				return nil, fmt.Errorf("-with: %s goes with a prompt, not a command", change)
			case with:
				step.with = change
			default:
				c := change
				steps = append(steps, queueStep{change: &c})
			}
			change = session.SettingsUpdate{}
		}
		steps = append(steps, step)
	}
	if !change.IsZero() {
		if with {
			return nil, fmt.Errorf("-with: %s needs a prompt after it", change)
		}
		steps = append(steps, queueStep{change: &change})
	}
	return steps, nil
}

// flagSet reports whether the command line set flag name.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// addSetting adds a "/key value" argument to u: /model, /effort,
// /approval, /permissions, /cwd, /summary, /tier. /model, /approval and /permissions need a value;
// the others with none clear it. The session checks the values.
func addSetting(u *session.SettingsUpdate, arg string) error {
	key, value, _ := strings.Cut(strings.TrimPrefix(arg, "/"), " ")
	value = strings.TrimSpace(value)
	var field **string
	switch key {
	case "model":
		field = &u.Model
	case "effort":
		field = &u.Effort
	case "approval":
		field = &u.Approval
	case "permissions": // Lesson 119
		field = &u.Permissions
	case "cwd":
		field = &u.Cwd
	case "summary":
		field = &u.Summary
	case "tier":
		field = &u.ServiceTier
	default:
		return fmt.Errorf("%q: no such setting: /model, /effort, /approval, /permissions, /cwd, /summary, /tier", arg)
	}
	if value == "" && (key == "model" || key == "approval" || key == "permissions") {
		return fmt.Errorf("%q: /%s needs a value", arg, key)
	}
	*field = session.Value(value)
	return nil
}

// since returns how long it has been since start. Tests swap it for a
// clock that stands still.
var since = func(start time.Time) func() time.Duration {
	return func() time.Duration { return time.Since(start) }
}

// queuePrinter prints a session as a client sees it, a line per thing
// that crosses a queue, with the time the client saw it.
type queuePrinter struct {
	w      io.Writer
	since  func() time.Duration
	shells map[string]bool // the ids of the user shell commands
	// settings: a setting changes in this session, or -catalog decides
	// them. Then each request says what it asked for, and each reply the
	// effort the server used.
	settings bool
	// catalog: -catalog. Each reply also says how many of its input
	// tokens the server had in its cache, and how many it reasoned for:
	// the effort it reports is the request's, which a
	// configuration_update does not change. Lesson 24.
	catalog bool
}

// update submits a change of settings, and prints the answer: in force,
// or why the change was refused. It reports whether it is in force.
func (q *queuePrinter) update(ctx context.Context, sess *session.Session, u session.SettingsUpdate) bool {
	q.submit("UpdateSettings %s", u)
	if _, err := sess.UpdateSettings(ctx, u); err != nil {
		q.line("←", "reply: "+err.Error())
		return false
	}
	q.line("←", "reply: in force")
	return true
}

// runCommand submits a user shell command, as Codex's "!" does, and reads
// the events up to its turn's last, or the Error that says it did not
// run. With interrupt, it submits Interrupt once the command is running.
func (q *queuePrinter) runCommand(ctx context.Context, sess *session.Session, command string, interrupt bool) error {
	id, err := sess.Submit(ctx, session.RunUserShellCommand{Command: command})
	if err != nil {
		return err
	}
	q.submit("RunUserShellCommand %q, id %s", command, id)
	q.shells[id] = true
	return q.readUntil(ctx, sess, func(ev session.Event) bool {
		switch ev.Msg.(type) {
		case session.ShellStarted:
			if interrupt && ev.ID == id {
				q.interrupt(ctx, sess)
			}
		case session.TurnComplete, session.TurnAborted, session.Error:
			return ev.ID == id
		}
		return false
	})
}

// steer submits each prompt with StartOrSteer, and prints the answers; a
// change of settings among them, with UpdateSettings. It returns the turns
// it started: a prompt that came after the turn was over starts one of its
// own.
func (q *queuePrinter) steer(ctx context.Context, sess *session.Session, steps []queueStep) []string {
	var started []string
	for _, step := range steps {
		if step.change != nil {
			q.update(ctx, sess, *step.change)
			continue
		}
		prompt := step.prompt
		var r session.TurnStart
		var err error
		if step.with.IsZero() {
			q.submit("StartOrSteer %q", prompt)
			r, err = sess.StartOrSteer(ctx, prompt)
		} else {
			q.submit("StartOrSteerWith %q, %s", prompt, step.with)
			r, err = sess.StartOrSteerWith(ctx, prompt, step.with)
		}
		if err != nil {
			q.line("←", "StartOrSteer: "+err.Error())
			continue
		}
		q.reply(r)
		if r.NotStarted == "" && !r.Steered {
			started = append(started, r.TurnID)
		}
	}
	return started
}

// beside submits each command, while a turn runs, and returns the ids of
// the submissions.
func (q *queuePrinter) beside(ctx context.Context, sess *session.Session, steps []queueStep) []string {
	var ids []string
	for _, step := range steps {
		id, err := sess.Submit(ctx, session.RunUserShellCommand{Command: step.command})
		if err != nil {
			q.submit("RunUserShellCommand %q: %v", step.command, err)
			continue
		}
		q.submit("RunUserShellCommand %q, id %s", step.command, id)
		ids = append(ids, id)
	}
	return ids
}

// interrupt submits Interrupt, and says so.
func (q *queuePrinter) interrupt(ctx context.Context, sess *session.Session) {
	id, err := sess.Submit(ctx, session.Interrupt{})
	if err != nil {
		q.submit("Interrupt: %v", err)
		return
	}
	q.submit("Interrupt, id %s", id)
}

func (q *queuePrinter) line(arrow, text string) {
	fmt.Fprintf(q.w, "%7.3fs %s %s\n", q.since().Seconds(), arrow, text)
}

func (q *queuePrinter) submit(format string, args ...any) {
	q.line("→", fmt.Sprintf(format, args...))
}

func (q *queuePrinter) reply(r session.TurnStart) {
	switch {
	case r.NotStarted != "" && r.Running != "" && r.NotStarted != session.NotIdle:
		// NotIdle says which turn runs too; its line stays as it was.
		q.line("←", fmt.Sprintf("reply: not started, %s (turn %s is running)", r.NotStarted, r.Running))
	case r.NotStarted != "":
		q.line("←", "reply: not started, "+string(r.NotStarted))
	case r.Steered:
		q.line("←", "reply: steered into turn "+r.TurnID)
	default:
		q.line("←", "reply: started turn "+r.TurnID)
	}
}

// readUntil reads and prints events until one satisfies stop, or the
// queue is closed (ErrClosed).
func (q *queuePrinter) readUntil(ctx context.Context, sess *session.Session, stop func(session.Event) bool) error {
	for {
		ev, err := sess.NextEvent(ctx)
		if err != nil {
			return err
		}
		q.line("←", fmt.Sprintf("%-6s %s", fmt.Sprintf("id=%q", ev.ID), q.describe(ev)))
		if stop(ev) {
			return nil
		}
	}
}

// describe says what an event says, in one line. A command's turn sends
// no request, and has no last message: its TurnComplete says neither.
func (q *queuePrinter) describe(ev session.Event) string {
	switch m := ev.Msg.(type) { // Lesson 52
	case session.ShellStarted:
		return describeMsg(m) + submission(ev.ID, m.Submission)
	case session.ShellDone:
		return describeMsg(m) + submission(ev.ID, m.Submission)
	}
	if done, ok := ev.Msg.(session.TurnComplete); ok && q.shells[ev.ID] {
		if done.Err != nil {
			return fmt.Sprintf("TurnComplete, error: %v", done.Err)
		}
		return "TurnComplete"
	}
	if te, ok := ev.Msg.(session.TurnEvent); ok && q.settings {
		switch e := te.Event.(type) {
		case engine.RequestSent:
			return fmt.Sprintf("%s, asks for %s%s", describeMsg(ev.Msg), modelEffort(e.Model, e.Effort), summaryTier(e.Summary, e.ServiceTier))
		case engine.ReplyReceived:
			s := describeMsg(ev.Msg)
			if r := e.Reply.Reasoning; r != nil && r.Effort != "" {
				s += ", the server used effort " + r.Effort
			}
			if u := e.Reply.Usage; u != nil && q.catalog {
				s += fmt.Sprintf(", cached %d of %d input tokens, %d reasoning tokens",
					u.InputTokensDetails.CachedTokens, u.InputTokens, u.OutputTokensDetails.ReasoningTokens)
			}
			return s
		}
	}
	return describeMsg(ev.Msg)
}

// modelEffort is a model and an effort in a few words.
func modelEffort(model, effort string) string {
	if effort == "" {
		return model + ", no effort"
	}
	return model + " " + effort
}

// summaryTier is a summary and a tier in a few words, if there are any.
func summaryTier(summary, tier string) string {
	var s string
	if summary != "" {
		s += ", summary " + summary
	}
	if tier != "" {
		s += ", tier " + tier
	}
	return s
}

// dropped says which reasoning items the server left out of the input,
// if any: ", the server dropped 1 reasoning item (model_mismatch)". The
// reasons are in the order of their names, each with its count when
// there are several. Lesson 35.
func dropped(r *codexapi.Response) string {
	n := r.DroppedReasoning()
	if n == nil {
		return ""
	}
	var total int
	reasons := slices.Sorted(maps.Keys(n))
	for i, reason := range reasons {
		total += n[reason]
		if len(reasons) > 1 {
			reasons[i] = fmt.Sprintf("%s %d", reason, n[reason])
		}
	}
	return fmt.Sprintf(", the server dropped %s (%s)", plural(total, "reasoning item"), strings.Join(reasons, ", "))
}

// describeMsg says what an event says, in one line.
func describeMsg(msg session.Msg) string {
	switch m := msg.(type) {
	case session.SessionConfigured:
		return fmt.Sprintf("SessionConfigured: model %s, tools %s", m.Model, strings.Join(m.Tools, ", "))
	case session.TurnStarted:
		return "TurnStarted"
	case session.TurnEvent:
		switch ev := m.Event.(type) {
		case engine.RequestSent:
			return fmt.Sprintf("RequestSent: request %d, %s", ev.N, plural(len(ev.Input), "item"))
		case engine.ReplyReceived:
			next := "done"
			if ev.FollowUp {
				next = "follow-up"
			}
			return fmt.Sprintf("ReplyReceived: reply %d, %s, %s%s", ev.N, plural(len(ev.Reply.Output), "item"), next, dropped(ev.Reply))
		case engine.ToolWriting:
			return fmt.Sprintf("ToolWriting: %s: %s", ev.Call.QualifiedName(), ev.News)
		case engine.ToolStarted:
			return fmt.Sprintf("ToolStarted: %s %s", ev.Call.QualifiedName(), arguments(ev.Call))
		case engine.ToolDone:
			return fmt.Sprintf("ToolDone: %s, %s", ev.Call.QualifiedName(), plural(strings.Count(strings.TrimRight(ev.Output, "\n"), "\n")+1, "line"))
		case engine.OutputCut: // Lesson 91
			fit := ""
			if ev.ToFit { // Lesson 106
				fit = ", to fit"
			}
			return fmt.Sprintf("OutputCut: %s, %d of %d tokens%s", ev.CallID, ev.Read, ev.Of, fit)
		case engine.InputRecorded:
			if it := ev.Item; it.Type == "message" && len(it.Content) > 0 {
				return fmt.Sprintf("InputRecorded: %s %q", it.Role, clip(it.Content[0].Text, 24))
			}
			if it := ev.Item; it.Type == "configuration_update" {
				return "InputRecorded: configuration_update, effort " + it.Reasoning.Effort
			}
			return "InputRecorded: " + ev.Item.Type
		case engine.Rerouted: // Lesson 36
			return fmt.Sprintf("Rerouted: reply %d came from %s, not %s", ev.N, ev.To, ev.From)
		case engine.VerificationRecommended: // Lesson 36
			return fmt.Sprintf("VerificationRecommended: reply %d, %s", ev.N, strings.Join(ev.Programs, ", "))
		case engine.SafetyBuffering: // Lesson 36
			return fmt.Sprintf("SafetyBuffering: reply %d, %s, faster model %q", ev.N, strings.Join(append(append([]string(nil), ev.UseCases...), ev.Reasons...), " "), ev.FasterModel)
		case engine.Warning: // Lesson 38
			return "Warning: " + ev.Message
		case engine.TurnDiff: // Lesson 57
			return fmt.Sprintf("TurnDiff: %v", ev.Files)
		case engine.PlanUpdate: // Lesson 58
			return fmt.Sprintf("PlanUpdate: %d of %s done", ev.Done(), plural(len(ev.Steps), "step"))
		case engine.QuestionsPosted: // Lesson 62
			return fmt.Sprintf("QuestionsPosted: call %s, %s", ev.CallID, plural(len(ev.Questions), "question"))
		}
	case session.TurnComplete:
		if m.Err != nil {
			return fmt.Sprintf("TurnComplete: %s, error: %v", plural(m.Result.Requests, "request"), m.Err)
		}
		return fmt.Sprintf("TurnComplete: %s, last message %q", plural(m.Result.Requests, "request"), clip(m.Result.LastMessage, 24))
	case session.TurnAborted:
		return "TurnAborted: " + string(m.Reason)
	case session.ShutdownComplete:
		return "ShutdownComplete"
	case session.ShellStarted:
		return "ShellStarted: " + m.Command
	case session.ShellDone:
		return fmt.Sprintf("ShellDone: exit %d, %s", m.ExitCode, plural(lines(m.Output), "line"))
	case session.Spent: // Lesson 89
		if m.Entry.Counts == nil {
			return fmt.Sprintf("Spent: not said (%s)", m.Entry.Unsaid)
		}
		return fmt.Sprintf("Spent: %d in, %d out", m.Entry.Counts.Input, m.Entry.Counts.Output)
	case session.LimitLow: // Lesson 90
		return "LimitLow: " + m.Say(time.Now())
	case session.Error:
		return fmt.Sprintf("Error: %v", m.Err)
	case session.SettingsApplied:
		st := m.Settings
		cwd := st.Cwd
		if cwd == "" {
			cwd = "(the process's)"
		}
		return fmt.Sprintf("SettingsApplied: %s, approval %s, cwd %s%s", modelEffort(st.Model, st.Effort), st.Approval, cwd, summaryTier(st.Summary, st.ServiceTier))
	}
	return fmt.Sprintf("%T", msg)
}

// submission says which submission asked for a command that runs beside
// turn, whose id its events carry; nothing for a command with a turn of
// its own.
func submission(turn, id string) string {
	if id == turn {
		return ""
	}
	return " (submission " + id + ")"
}

// lines counts the lines of a command's output.
func lines(output string) int {
	if output == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(output, "\n"), "\n") + 1
}

// plural is n and the word, with an s unless n is 1.
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
