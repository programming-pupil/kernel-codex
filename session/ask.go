package session

import (
	"context"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/dynamic"
)

// Lesson 61: the model asks the user, and the turn waits for the answer.
// The question goes out as an event, UserInputRequested; the answer comes
// in as an operation, UserInputAnswer. The turn waits in its own
// goroutine, so the loop is free to take the answer in, or an Interrupt.

// UserInputRequested: the model asks the user, and the turn waits. Its ID
// is the turn's. The client shows the questions, and submits a
// UserInputAnswer with the turn's id and CallID.
//
// The question is closed once it is answered, or by the first of these: the
// call's ToolDone, or the turn's last event. No event of its own says so.
// Codex's RequestUserInput carries the call's id and the turn's.
type UserInputRequested struct {
	CallID    string // the call that asks
	Questions []ask.Question
	// Within is how long the turn waits for the answer; 0: as long as it
	// takes (Config.AskTimeout).
	Within time.Duration
	// Until is when that is over; the zero Time: never. By the time a client
	// reads of the question some of Within may be gone.
	Until time.Time
}

func (UserInputRequested) isMsg() {}

// UserInputAnswer is what the user said to a UserInputRequested. A question
// may be left out: the user did not answer it. If they closed them all,
// Answers is empty; the turn goes on, and the model reads that no answer came.
//
// If the answer is not taken, an Error with the submission's id says why:
// the question is closed (ErrNotWaiting), it was another turn's
// (ErrNotWaiting too), or there is an answer to a question nobody asked
// (ask.ErrUnknownQuestion; the question stays open). If it is taken, no
// event says so; the call's ToolDone follows. Codex's Op::UserInputAnswer
// names the turn alone, and an answer nobody waits for is only logged.
type UserInputAnswer struct {
	TurnID  string // the turn that asks
	CallID  string // UserInputRequested.CallID
	Answers ask.Answers
}

func (UserInputAnswer) isOp() {}

// waits are the lists of what a turn waits for the client to answer, one
// for each kind of request. The loop has them through the slot, the turn's
// calls through the turn's context. Codex's TurnState has them.
type waits struct {
	questions waitlist[ask.Answers]
	dynamic   waitlist[dynamic.Result] // Lesson 66
}

// ask puts questions to the user for the call callID and waits: it is the
// turn's tools.Turn.Ask. The turn being stopped ends ctx, and the wait
// with it: whatever a stopped turn waited for is given up by that alone.
// Codex empties its maps itself, after it cancelled the task, in that
// order: the other way round, a call would take the empty map for the
// user's no, and the model would read of a refusal nobody made
// (core/src/tasks/mod.rs).
func (tc *turnContext) ask(ctx context.Context, callID string, qs []ask.Question) (ask.Answers, error) {
	within := tc.cfg.AskTimeout
	var until time.Time
	if within > 0 {
		until = time.Now().Add(within)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadlineCause(ctx, until, &ask.TimeoutError{After: within})
		defer cancel()
	}
	return tc.waits.questions.wait(ctx, callID,
		func(a ask.Answers) (ask.Answers, error) { return ask.Accept(qs, a) },
		func() { tc.emit(UserInputRequested{CallID: callID, Questions: qs, Within: within, Until: until}) })
}

// takeAnswer hands the user's answer to the call that waits for it, or
// says why it cannot. It runs in the loop.
func (s *Session) takeAnswer(op UserInputAnswer) error {
	w, err := s.waiting(op.TurnID)
	if err != nil {
		return err
	}
	return w.questions.answer(op.CallID, op.Answers)
}
