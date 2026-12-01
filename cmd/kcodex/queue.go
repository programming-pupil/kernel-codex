package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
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

// runDebugQueue runs one turn per prompt, one after another, in one
// session, then shuts it down. A prompt that starts with "!" is a command
// the user runs, without the model. -x busy submits each
// prompt, not command, a second time while its turn is running. -x
// interrupt submits Interrupt once the first prompt or command has
// started: its first request is out, or the command is running. -x steer
// submits the first prompt with StartOrSteer, and the others after it,
// with StartOrSteer too, once its first request is out: they go into its
// turn.
func runDebugQueue(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug queue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "medium", "reasoning effort")
	experiment := fs.String("x", "", "busy: submit each prompt again while its turn is running; "+
		"interrupt: interrupt the first prompt or command once it has started; "+
		"steer: steer the prompts after the first into its turn")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *experiment {
	case "", "busy", "interrupt", "steer":
	default:
		fmt.Fprintf(stderr, "kcodex: unknown experiment %q\n", *experiment)
		return 2
	}
	prompts := fs.Args()
	if len(prompts) == 0 {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	var steerIn []string // with -x steer: what goes into the first prompt's turn
	if *experiment == "steer" {
		for _, p := range prompts {
			if strings.HasPrefix(p, "!") {
				fmt.Fprintln(stderr, "kcodex: -x steer takes prompts, not commands")
				return 2
			}
		}
		prompts, steerIn = prompts[:1], prompts[1:]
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
	sess := session.Start(ctx, session.Config{
		Engine: engine.Config{
			Model:     m,
			ModelName: *name,
			Reasoning: &codexapi.Reasoning{Effort: *effort},
			Tools:     reg.Specs(),
			RunTool:   reg.Run,
		},
		Instructions: turnInstructions,
	})
	q := &queuePrinter{w: stdout, since: since(time.Now()), shells: map[string]bool{}}
	// The first event comes before any submission: the session is up.
	// Codex's ThreadManager reads it first too.
	if err := q.readUntil(ctx, sess, func(session.Event) bool { return true }); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	interrupt := *experiment == "interrupt" // the first prompt or command only
	for _, prompt := range prompts {
		if command, ok := strings.CutPrefix(prompt, "!"); ok {
			if err := q.runCommand(ctx, sess, strings.TrimSpace(command), interrupt); err != nil {
				fmt.Fprintln(stderr, "kcodex:", err)
				return 1
			}
			interrupt = false
			continue
		}
		var start session.TurnStart
		if *experiment == "steer" {
			q.submit("StartOrSteer %q", prompt)
			start, err = sess.StartOrSteer(ctx, prompt)
		} else {
			q.submit("StartTurn %q", prompt)
			start, err = sess.StartTurn(ctx, prompt)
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
		if err := q.readUntil(ctx, sess, func(ev session.Event) bool {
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
			case session.TurnComplete, session.TurnAborted:
				delete(turns, ev.ID)
				return len(turns) == 0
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

// steer submits each prompt with StartOrSteer, and prints the answers. It
// returns the turns it started: a prompt that came after the turn was
// over starts one of its own.
func (q *queuePrinter) steer(ctx context.Context, sess *session.Session, prompts []string) []string {
	var started []string
	for _, prompt := range prompts {
		q.submit("StartOrSteer %q", prompt)
		r, err := sess.StartOrSteer(ctx, prompt)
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
	if done, ok := ev.Msg.(session.TurnComplete); ok && q.shells[ev.ID] {
		if done.Err != nil {
			return fmt.Sprintf("TurnComplete, error: %v", done.Err)
		}
		return "TurnComplete"
	}
	return describeMsg(ev.Msg)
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
			return fmt.Sprintf("ReplyReceived: reply %d, %s, %s", ev.N, plural(len(ev.Reply.Output), "item"), next)
		case engine.ToolStarted:
			return fmt.Sprintf("ToolStarted: %s %s", ev.Call.Name, ev.Call.Arguments)
		case engine.ToolDone:
			return fmt.Sprintf("ToolDone: %s, %s", ev.Call.Name, plural(strings.Count(strings.TrimRight(ev.Output, "\n"), "\n")+1, "line"))
		case engine.InputRecorded:
			if it := ev.Item; it.Type == "message" && len(it.Content) > 0 {
				return fmt.Sprintf("InputRecorded: %s %q", it.Role, clip(it.Content[0].Text, 24))
			}
			return "InputRecorded: " + ev.Item.Type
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
	case session.Error:
		return fmt.Sprintf("Error: %v", m.Err)
	}
	return fmt.Sprintf("%T", msg)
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
