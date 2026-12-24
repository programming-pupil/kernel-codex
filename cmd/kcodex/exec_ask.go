package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/internal/tty"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
)

// Lesson 61: the model asks, and kcodex exec puts the question to the user
// at the terminal it runs on, and reads a line. The TUI of a later lesson
// has a panel for it. Codex's exec asks nobody: it refuses every question
// ("request_user_input is not supported in exec mode").

// askWait is how long a question waits for an answer, if -ask-wait does
// not say: long enough to read it and to think, short enough that a run
// left alone comes to its end. Codex's TUI gives a question that does not
// block as long: 60 seconds of quiet, then a countdown of 60.
const askWait = 2 * time.Minute

// canAsk says whether kcodex exec lets the model ask: the config does not
// say no, and there is somebody to answer, as far as one can tell: stdin
// and stderr are a terminal, not a pipe, a file, a CI job's log. Without a
// shell there is nothing the model could ruin: it is told to ask before it
// deletes, and has nothing to delete with, so the tool, sent with every
// request, would be paid for and not used.
func canAsk(cfg config.ToolsConfig, shell bool, stderr io.Writer) bool {
	return shell && cfg.AskUser() && isTerminal(stdin) && isTerminal(stderr)
}

// execAsker is kcodex exec's kc.Config.Ask, and, for a model that does not
// wait for its answers, what shows its questions and brings the answers
// back (exec_ask_async.go).
type execAsker struct {
	term *terminal
	p    *execPrinter

	mu     sync.Mutex
	closed bool
	asking sync.WaitGroup

	posted postedQuestions // Lesson 62
}

// errBackground: kcodex was started with &. The question is given up at
// once: to wait for a person who has something else in front of them would
// hold the run up, and to read the terminal would stop it.
var errBackground = errors.New("kcodex runs in the background of this terminal, and nobody can type an answer")

// ask shows the questions one after another, and reads a line for each.
func (a *execAsker) ask(ctx context.Context, r kc.AskRequest) (kc.Answers, error) {
	a.mu.Lock()
	if a.closed || ctx.Err() != nil {
		a.mu.Unlock()
		return nil, context.Canceled // the turn is over: print nothing below its end
	}
	a.asking.Add(1)
	a.mu.Unlock()
	defer a.asking.Done()

	if !a.term.foreground() {
		return nil, errBackground
	}
	defer a.standAside()() // Lesson 62
	a.term.discard()
	answers := kc.Answers{}
	for i, q := range r.Questions {
		a.p.question(ctx, q, i+1, len(r.Questions))
		line, err := a.term.line(ctx)
		switch {
		case ctx.Err() != nil:
			a.p.noAnswer(ctx.Err())
			return nil, ctx.Err()
		case errors.Is(err, io.EOF): // Ctrl+D: not this one, nor the others
			a.p.noAnswer(nil)
			return answers, nil
		case err != nil:
			return nil, fmt.Errorf("read the answer: %w", err)
		}
		said := pick(q, line)
		if said != "" {
			answers[q.ID] = []string{said}
		}
		a.p.answered(said)
	}
	return answers, nil
}

// close waits for a question still on the screen, whose ctx has ended, to
// be done with it, and lets no other come: what kcodex prints of the turn's
// end goes below. The posted questions are given up. It returns how many
// questions the model did not wait for were not answered.
func (a *execAsker) close() (left int) {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.settle()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.giveUp()
	for a.posted.serving {
		a.wait(context.Background())
	}
	return len(a.posted.left) + len(a.posted.late)
}

// settle is close for one turn that is over, with another to come perhaps:
// the ctxs of its questions have ended, so none comes any more.
func (a *execAsker) settle() {
	a.mu.Lock()
	a.posted.over = true
	a.mu.Unlock()
	a.asking.Wait()
}

// pick is what line answers to q: the label of an option, by its number
// alone, or else what the user wrote. "3 月以前的" starts with a number and
// is not one; "7" with three options is no option either, but may well be
// the answer (how many days?), so the model gets it as it is.
func pick(q kc.Question, line string) string {
	line = strings.TrimSpace(line)
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(q.Options) {
		return q.Options[n-1].Label
	}
	return line
}

// terminal reads lines the user types. A read cannot be called off: when a
// question is closed before it is answered, the read goes on, and what it
// brings in is for the next question, if one was asked by then, and for
// nobody if not. There is never more than one read under way.
type terminal struct {
	in io.Reader // stdin
	r  *bufio.Reader

	mu      sync.Mutex
	reading bool
	to      chan typedLine // whose the next line is: the last question's
}

type typedLine struct {
	s   string
	err error
}

func newTerminal(in io.Reader) *terminal { return &terminal{in: in, r: bufio.NewReader(in)} }

// line waits for the next line, or for ctx to end.
func (t *terminal) line(ctx context.Context) (string, error) {
	to := make(chan typedLine, 1) // room for a line that comes too late: nobody takes it out
	t.mu.Lock()
	t.to = to
	if !t.reading {
		t.reading = true
		go t.read()
	}
	t.mu.Unlock()
	select {
	case l := <-to:
		return l.s, l.err
	case <-ctx.Done():
	}
	select {
	case l := <-to: // it came just before: it is for this question, and no other gets it
		return l.s, l.err
	default:
		return "", ctx.Err()
	}
}

func (t *terminal) read() {
	s, err := t.r.ReadString('\n')
	if s != "" {
		err = nil // a last line with no end
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.reading = false
	t.to <- typedLine{s, err}
}

func (t *terminal) discard() {
	if f, ok := t.in.(*os.File); ok {
		_ = tty.Discard(f) // what was typed ahead then counts: no worse than most programs
	}
}

func (t *terminal) foreground() bool {
	f, ok := t.in.(*os.File)
	return !ok || tty.Foreground(f)
}

// requestUserInput is the tool whose calls are shown as questions, not as
// calls.
const requestUserInput = "request_user_input"

// requestUserInputAsync is the other such tool (Lesson 62).
const requestUserInputAsync = "request_user_input_async"

// question shows question n of the total of a call, and how to answer it.
func (p *execPrinter) question(ctx context.Context, q kc.Question, n, total int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	title := "question"
	if total > 1 {
		title = fmt.Sprintf("question %d of %d", n, total)
	}
	p.choices(title, q)
	left := ""
	if d, ok := ctx.Deadline(); ok {
		left = fmt.Sprintf(" (%s left)", time.Until(d).Round(time.Second))
	}
	fmt.Fprintln(p.w, p.style("a number, or an answer of your own; Enter alone skips it"+left, dim))
	fmt.Fprint(p.w, "> ")
}

// choices prints a question, under title, and the options there are.
func (p *execPrinter) choices(title string, q kc.Question) {
	fmt.Fprintln(p.w, p.style(title, italic, magenta))
	fmt.Fprintln(p.w, p.style(oneLine(q.Question), bold))
	for i, o := range q.Options {
		line := fmt.Sprintf("  %d. %s", i+1, oneLine(o.Label))
		if d := oneLine(o.Description); d != "" {
			line += p.style("  "+d, dim)
		}
		fmt.Fprintln(p.w, line)
	}
	p.shown = ""
}

// answered says how the line was taken: "1" may have been meant as a
// number, not as the first option.
func (p *execPrinter) answered(said string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if said == "" {
		said = "(skipped)"
	}
	fmt.Fprintln(p.w, p.style("→ "+said, cyan))
}

// noAnswer ends the line the user did not: why, err says; nil: Ctrl+D.
func (p *execPrinter) noAnswer(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.w)
	switch {
	case err == nil:
		fmt.Fprintln(p.w, p.style("→ (skipped)", cyan))
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(p.w, p.style("no answer in time: the model goes on without one", yellow))
	}
}

// oneLine is s with nothing in it that moves the cursor: the model wrote
// it, and what the user agrees to must be what they see.
func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}
