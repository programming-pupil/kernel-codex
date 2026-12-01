package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 8: kcodex exec, the first command made for people rather than for
// looking inside kcodex. It runs one turn, as debug turn does, but shows
// it the way a user wants it: the steps on stderr, as they happen, and the
// answer, alone, on stdout, so that `> answer.md` or `$(…)` gets the
// answer and nothing else. Codex's counterpart is codex exec
// (exec/src/lib.rs).
//
// Lesson 9: exec no longer calls the engine. It starts a session, submits
// the prompt, and reads events until its turn is complete; the engine runs
// in the session's goroutine. What it prints is the same.
//
// Lesson 11: Ctrl+C stops the turn, not the session: it is submitted as
// Interrupt, and the turn ends with TurnAborted.

const execUsage = `Usage: kcodex exec [-m model] [-e effort] [-color auto|always|never] [PROMPT | -]

Run one turn: kcodex sends the prompt, runs the tools the model calls
(read_file, list_dir, below the working directory), and goes on until the
model is done. Each step goes to stderr, colored if it is a terminal;
the answer goes to stdout.

The prompt is the argument. Without one, or with "-", it is read from
stdin; with one, anything piped into stdin is added below it, in a <stdin>
block: git diff | kcodex exec "review this change".

Exit status: 0 the turn ended, its answer (if any) on stdout; 1 it
failed or was interrupted (Ctrl+C); 2 the command line or prompt was wrong.
`

// execInstructions asks the model to say what it is about to do: those
// notes are what lets the person watching follow along.
const execInstructions = "你是 kcodex，一个编程助手，在用户的工作目录里回答问题。需要时用工具看目录和文件，" +
	"调用工具之前，先用一句话告诉用户你要看什么。回答简短。"

// runExec runs "kcodex exec".
func runExec(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, execUsage) }
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "medium", "reasoning effort")
	colorMode := fs.String("color", "auto", "color the steps: auto (on a terminal), always or never")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	color, err := wantColor(*colorMode, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	prompt, err := readPrompt(strings.Join(fs.Args(), " "), stdin, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "kcodex: %v\n\n%s", err, execUsage)
		return 2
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

	// Ctrl+C stops the turn instead of killing kcodex on the spot, so it
	// can say so and exit with 1. A second Ctrl+C, once the first has
	// been seen, kills it as usual.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt)
	defer signal.Stop(sigs)

	reg := builtinTools(root)
	p := &execPrinter{w: stderr, color: color}
	p.header(*name, *effort, reg.Specs(), prompt)
	// The session lasts until exec is done: Ctrl+C stops only the turn.
	sess := session.Start(context.Background(), session.Config{
		Engine: engine.Config{
			Model:     m,
			ModelName: *name,
			Reasoning: &codexapi.Reasoning{Effort: *effort},
			Tools:     reg.Specs(),
			RunTool:   reg.Run,
			// Lesson 13: calls start as they come in, the ones that only
			// read side by side; Codex's exec does the same.
			Process:  engine.Streaming,
			Parallel: reg.Parallel,
			// Lesson 15: a request that failed for a reason that may pass
			// goes out again, up to five times; a server that cannot be
			// reached is waited for. Codex's defaults.
			Retry: engine.Retry{Max: 5, Offline: engine.WaitForNetwork},
		},
		Instructions: execInstructions,
	})
	// With a context that never ends, ShutdownAndWait cannot fail.
	defer func() { _ = sess.ShutdownAndWait(context.Background()) }()
	res, err := execTurn(sess, prompt, p, sigs)
	if err != nil {
		if errors.Is(err, errInterrupted) || errors.Is(err, context.Canceled) {
			p.interrupted()
		} else {
			p.failed(fmt.Errorf("request %d: %w", res.Requests, err))
		}
	}
	p.tokens()
	if err != nil {
		return 1
	}
	// The answer is on stderr already, the last of the steps. stdout gets
	// it again, alone, for whoever reads stdout: a file, a pipe, a script.
	// When both go to the same terminal, it would only show twice.
	sameTerminal := isTerminal(stdout) && isTerminal(stderr)
	if res.LastMessage != "" && !sameTerminal {
		fmt.Fprintln(stdout, res.LastMessage)
	}
	return 0
}

// execTurn submits the prompt and reads events until its turn is over,
// printing the turn's steps as they come. The first signal from sigs,
// Ctrl+C, interrupts the turn. It reads with a context that never ends:
// after Ctrl+C the events go on, up to the turn's last event, TurnComplete
// or TurnAborted, which says how it ended. Codex's exec reads on the same
// way, until the turn is over (finish_turn).
func execTurn(sess *session.Session, prompt string, p *execPrinter, sigs chan os.Signal) (engine.Result, error) {
	ctx := context.Background()
	start, err := sess.StartTurn(ctx, prompt)
	if err != nil {
		return engine.Result{}, err
	}
	if start.NotStarted != "" {
		return engine.Result{}, fmt.Errorf("turn not started: %s", start.NotStarted)
	}
	defer interruptOnSignal(sess, sigs)()
	for {
		ev, err := sess.NextEvent(ctx)
		if err != nil {
			return engine.Result{}, err
		}
		if ev.ID != start.TurnID {
			continue // not this turn's
		}
		switch m := ev.Msg.(type) {
		case session.TurnEvent:
			p.print(m.Event)
		case session.TurnComplete:
			return m.Result, m.Err
		case session.TurnAborted:
			return engine.Result{}, errInterrupted
		}
	}
}

// errInterrupted: the turn ended with TurnAborted, stopped before it was
// over.
var errInterrupted = errors.New("turn interrupted")

// interruptOnSignal submits Interrupt on the first signal from sigs, then
// stops listening: a second Ctrl+C kills kcodex, as usual. It is called
// once the turn has started, so that a Ctrl+C that came before, waiting
// in sigs, stops the turn too, as in Codex's exec: an Interrupt submitted
// before the turn would find nothing to stop. Call the func it returns
// once the turn is over.
func interruptOnSignal(sess *session.Session, sigs chan os.Signal) (stop func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-sigs:
			signal.Stop(sigs)
			_, _ = sess.Submit(context.Background(), session.Interrupt{})
		case <-done:
		}
	}()
	return func() { close(done) }
}

// isTerminal reports whether w is a terminal, the way a shell window is:
// a character device. A file, a pipe or a test's buffer is not; nor is
// /dev/null, a character device too: `2>/dev/null` hides the steps, and the
// answer must still go to stdout. Tests swap it to play a terminal.
var isTerminal = func(w any) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}
