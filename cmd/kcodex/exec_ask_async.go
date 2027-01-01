package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
)

// Lesson 62: the model asks, and goes on. kcodex exec shows the question
// where it comes, among the turn's steps, and reads a line whenever the
// user types one. The answer goes into the turn if it still runs; if it is
// over, into a turn of its own. So exec, the turn done and a question
// open, waits for the answer a while (rest), and runs another turn for it.
//
// Codex's TUI takes the questions off its panel when the turn is over. Its
// exec prints them, and nobody can answer.

// postedQuestions are the questions the model did not wait for, and what
// has become of them. execAsker.mu guards them.
type postedQuestions struct {
	// steer puts an answer into the turn running: Session.Steer.
	steer func(context.Context, string) error

	open []kc.PostedQuestion // to be answered, oldest first; the first is on the screen
	left []kc.PostedQuestion // skipped, or given up on: the session has them open
	late []kc.QuestionReply  // answers that came with no turn running

	serving bool               // a serve reads lines for open
	aside   int                // questions that hold the turn up: they have the terminal first
	cut     context.CancelFunc // ends serve's wait for a line; nil: it waits for none
	over    bool               // no turn is running: exec waits for the answers
	until   time.Time          // until then; zero: for as long as it takes

	changed chan struct{} // closed, and a new one made, when serving or aside changes
}

// change tells who waits (wait) that something has changed. a.mu is held.
func (a *execAsker) change() {
	if a.posted.changed != nil {
		close(a.posted.changed)
	}
	a.posted.changed = make(chan struct{})
}

// wait lets go of a.mu until something changes, or ctx ends: false then.
func (a *execAsker) wait(ctx context.Context) bool {
	changed := a.posted.changed
	a.mu.Unlock()
	defer a.mu.Lock()
	select {
	case <-changed:
		return true
	case <-ctx.Done():
		return false
	}
}

// watch is the on of a Run whose questions a brings to the user.
func (a *execAsker) watch(ev kc.Event) {
	a.p.print(ev)
	if q, ok := ev.(kc.QuestionsPosted); ok {
		a.post(q.Questions)
	}
}

// post shows the first of qs, and has the lines the user types from now on
// answer them, one after another. It does not wait.
func (a *execAsker) post(qs []kc.PostedQuestion) {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := &a.posted
	if !a.term.foreground() {
		q.left = append(q.left, qs...)
		a.p.print(engine.Warning{Message: errBackground.Error()})
		return
	}
	q.open = append(q.open, qs...)
	if q.serving || len(q.open) == 0 {
		return // they come after those already there
	}
	a.term.discard()
	q.serving = true
	a.change()
	if !q.over { // else rest shows it
		a.show()
	}
	go a.serve()
}

// show prints the first open question, if there is one and the terminal
// is free. a.mu is held.
func (a *execAsker) show() {
	if q := &a.posted; len(q.open) > 0 && q.aside == 0 {
		a.p.postedQuestion(q.open[0], len(q.open)-1, q.over, q.until)
	}
}

// serve reads a line for each open question, until there is none.
func (a *execAsker) serve() {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := &a.posted
	for len(q.open) > 0 {
		if q.aside > 0 {
			a.wait(context.Background())
			continue
		}
		var ctx context.Context
		ctx, q.cut = context.WithCancel(context.Background())
		a.mu.Unlock()
		line, err := a.term.line(ctx)
		a.mu.Lock()
		q.cut()
		q.cut = nil
		switch {
		case errors.Is(err, context.Canceled): // the terminal is another's, or nobody is asked any more
			continue
		case errors.Is(err, io.EOF): // Ctrl+D: not this one, nor the others
			a.p.noAnswer(nil)
		case err != nil:
			a.p.print(engine.Warning{Message: fmt.Sprintf("read the answer: %v", err)})
		}
		if err != nil {
			a.giveUp()
			break
		}
		if len(q.open) > 0 { // else given up just now
			a.answer(line)
		}
	}
	q.serving = false
	a.change()
}

// answer takes line as what the user says to the first open question, and
// shows the next. a.mu is held, but not while the answer goes to the
// session: that may take a moment.
func (a *execAsker) answer(line string) {
	q := &a.posted
	first := q.open[0]
	q.open = q.open[1:]
	said := pick(kc.Question{Options: offered(first)}, line)
	a.p.answered(said)
	if said == "" {
		q.left = append(q.left, first)
		a.show()
		return
	}
	r := first.Reply(said)
	a.mu.Unlock()
	err := q.steer(context.Background(), kc.ReplyMessage(r))
	a.mu.Lock()
	switch {
	case errors.Is(err, kc.ErrNoTurn): // for the turn rest is asked for
		q.late = append(q.late, r)
	case err != nil:
		q.left = append(q.left, first)
		a.p.print(engine.Warning{Message: fmt.Sprintf("the model does not get the answer: %v", err)})
	}
	a.show()
}

// offered are q's options, as pick takes them.
func offered(q kc.PostedQuestion) []kc.QuestionOption {
	options := make([]kc.QuestionOption, len(q.Options))
	for i, o := range q.Options {
		options[i].Label = o
	}
	return options
}

// giveUp asks no more of the open questions: the session keeps them. a.mu
// is held.
func (a *execAsker) giveUp() {
	q := &a.posted
	q.left, q.open = append(q.left, q.open...), nil
	if q.cut != nil {
		q.cut()
	}
}

// standAside takes the terminal from the posted questions for one the turn
// waits for; the func it returns gives it back.
func (a *execAsker) standAside() (back func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := &a.posted
	q.aside++
	if q.cut != nil {
		q.cut()
	}
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		q.aside--
		a.show()
		a.change()
	}
}

// rest is what exec does once a turn is over: it waits until each open
// question is answered or skipped, for as long as within (0: as long as it
// takes), or until ctx ends. It returns the answers no turn has had, as
// the message to start the next with, "" if there are none.
func (a *execAsker) rest(ctx context.Context, within time.Duration) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := &a.posted
	waits := ctx
	q.until = time.Time{}
	if within > 0 {
		q.until = time.Now().Add(within)
		var cancel context.CancelFunc
		waits, cancel = context.WithDeadline(ctx, q.until)
		defer cancel()
	}
	a.show() // again: the question is far above the answer by now, and time runs from here
	for q.serving && a.wait(waits) {
	}
	if q.serving && len(q.open) > 0 {
		a.p.unanswered(waits.Err())
		a.giveUp()
	}
	for q.serving { // it puts away the line it has, if any
		a.wait(context.Background())
	}
	if len(q.late) == 0 || ctx.Err() != nil { // Ctrl+C: no more turns, and no model for the answers
		return ""
	}
	said := kc.ReplyMessage(q.late...)
	q.late, q.over = nil, false
	return said
}

// postedQuestion shows a question the model does not wait for. While the
// turn runs, its steps go on below: no "> ", which they would write over.
// Once it is over, exec waits, until then if not zero.
func (p *execPrinter) postedQuestion(q kc.PostedQuestion, more int, over bool, until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	title := "question"
	if more > 0 {
		title += fmt.Sprintf(", %d more after it", more)
	}
	if !over {
		title += " (the model goes on meanwhile)"
	}
	p.choices(title, kc.Question{Question: q.Title, Options: offered(q)})
	how := "a number, or an answer of your own"
	if len(q.Options) == 0 {
		how = "an answer"
	}
	how += "; Enter alone skips it"
	if !over {
		fmt.Fprintln(p.w, p.style(how, dim))
		return
	}
	if !until.IsZero() {
		how += fmt.Sprintf(" (%s left)", time.Until(until).Round(time.Second))
	}
	fmt.Fprintln(p.w, p.style(how, dim))
	fmt.Fprint(p.w, "> ")
}

// unanswered ends the line the user did not, the wait over: why, err says.
func (p *execPrinter) unanswered(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.w)
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(p.w, p.style("no answer in time", yellow))
	}
}

// leftOpen says how many questions nobody answered, and how to be asked
// them again.
func (p *execPrinter) leftOpen(n int, saved bool) {
	if n == 0 {
		return
	}
	s := plural(n, "question") + " not answered"
	if saved {
		flag := ""
		if p.yolo {
			flag = "-yolo "
		}
		s += ": kcodex exec resume " + flag + p.session + " asks again"
	}
	fmt.Fprintln(p.w, p.style(s, dim))
}
