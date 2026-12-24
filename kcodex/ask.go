package kcodex

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 61: the model asks the user in the middle of a turn, and the
// program that embeds kcodex puts the question to them (Config.Ask).

// Question is one question of the model's, with the answers it offers
// (ask.Question); QuestionOption is one of those (ask.Option).
type (
	Question       = ask.Question
	QuestionOption = ask.Option
)

// Answers is what the user said, by the id of the question: the labels
// they picked, or what they wrote instead (ask.Answers).
type Answers = ask.Answers

// AskRequest is what the model asks: one to three questions, and where
// they come from, for a program with many sessions.
type AskRequest struct {
	SessionID, TurnID, CallID string
	Questions                 []Question
}

// asking puts the questions of the turn a Run is reading to Config.Ask,
// each in a goroutine of its own, so that Run goes on reading the turn's
// events meanwhile.
type asking struct {
	*openCalls
	s   *Session
	ask func(context.Context, AskRequest) (Answers, error)
}

// put has the program ask the user. Its ctx ends when the question is
// closed: answered some other way, out of time, the turn over.
func (k *asking) put(turnID string, m session.UserInputRequested) {
	if k.ask == nil {
		// No tool of the facade asks then; one of the program's own did
		// (tools.Turn.Ask). Nobody would answer it.
		k.answer(turnID, m.CallID, nil)
		return
	}
	ctx := k.begin(m.CallID, m.Within)
	go func() {
		a, err := k.ask(ctx, AskRequest{SessionID: k.s.ID(), TurnID: turnID, CallID: m.CallID, Questions: m.Questions})
		if ctx.Err() != nil {
			return // closed meanwhile: nobody waits for an answer
		}
		if err == nil {
			_, err = ask.Accept(m.Questions, a) // refused, it would leave the question open, with nobody to answer it
		}
		if err != nil {
			k.note(fmt.Sprintf("Config.Ask: %v: the model is told the user did not answer", err))
			a = nil
		}
		k.answer(turnID, m.CallID, a)
	}()
}

func (k *asking) answer(turnID, callID string, a Answers) {
	// Not k.ctx: a turn being stopped takes no answer, and says so to
	// nobody. The session is over: then so is the turn.
	_, _ = k.s.s.Submit(context.Background(), session.UserInputAnswer{TurnID: turnID, CallID: callID, Answers: a})
}

// openCalls are the calls of the turn a Run is reading that wait for the
// program: a question to the user, or a tool of the host's (Lesson 66).
type openCalls struct {
	ctx context.Context // Run's

	open map[string]context.CancelFunc // by call; only Run's goroutine touches it

	mu    sync.Mutex
	notes []string // for Run to report, in its own goroutine
}

// begin is the ctx for the program to work on call callID with, for within
// at most; 0: as long as it takes. It ends once the call is over (closed),
// or Run's does.
func (k *openCalls) begin(callID string, within time.Duration) context.Context {
	var ctx context.Context
	var cancel context.CancelFunc
	if within > 0 {
		ctx, cancel = context.WithTimeout(k.ctx, within)
	} else {
		ctx, cancel = context.WithCancel(k.ctx)
	}
	if k.open == nil {
		k.open = map[string]context.CancelFunc{}
	}
	k.open[callID] = cancel
	return ctx
}

// closed ends the ctx of call callID, if it has one.
func (k *openCalls) closed(callID string) {
	if cancel := k.open[callID]; cancel != nil {
		cancel()
		delete(k.open, callID)
	}
}

// close ends them all: the turn is over.
func (k *openCalls) close() {
	for id := range k.open {
		k.closed(id)
	}
}

func (k *openCalls) note(message string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.notes = append(k.notes, message)
}

// report hands on what there is to say of the calls, a Warning each. A
// note is there before the answer it goes with is submitted, so it comes
// before the call's ToolDone.
func (k *openCalls) report(on func(Event)) {
	k.mu.Lock()
	notes := k.notes
	k.notes = nil
	k.mu.Unlock()
	for _, n := range notes {
		if on != nil {
			on(engine.Warning{Message: n})
		}
	}
}
