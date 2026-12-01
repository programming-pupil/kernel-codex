package session

import (
	"context"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 12: input that comes while a turn runs goes into that turn. It
// waits in the turn's own buffer; the turn records it before its next
// request, after all it has recorded so far, so it lands where the round
// ended and the history has one writer still.

// pendingInput is a turn's buffer: what came in while it ran, waiting for
// its next request. The loop puts, the turn takes: two goroutines, so it
// has a lock, held only to add to the slice or take it. It lives and dies
// with its turn. It holds items, not text: the engine knows nothing of
// steering, only of items that came in while the turn ran. Codex's is
// TurnState.pending_input (core/src/state/turn.rs).
type pendingInput struct {
	mu    sync.Mutex
	items []codexapi.Item
}

// put adds it at the end.
func (p *pendingInput) put(it codexapi.Item) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = append(p.items, it)
}

// take returns every item, oldest first, and leaves the buffer empty. It
// is the turn's Config.Pending.
func (p *pendingInput) take() []codexapi.Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	items := p.items
	p.items = nil
	return items
}

// inputMode is what user input asks for. Codex's TurnInputMode has the
// same, and one more (ContinueIfIdle, for core's own use).
type inputMode int

const (
	ifIdle    inputMode = iota // start a turn if none is running (StartTurn)
	orSteer                    // start one, or steer into the one running (StartOrSteer)
	steerOnly                  // steer into the turn named, and only that (Steer)
)

// Why input went into no turn, besides NotIdle. Codex's
// NotSubmittedReason has these, and more for what kcodex has not yet.
const (
	// NoActiveTurn: Steer found no turn running.
	NoActiveTurn Reason = "no active turn"
	// ExpectedTurnMismatch: Steer named a turn, and another one runs;
	// TurnStart.Running says which.
	ExpectedTurnMismatch Reason = "expected turn mismatch"
	// EmptyInput: there is nothing to steer in. An empty message would
	// cost a request and tell the model nothing.
	EmptyInput Reason = "empty input"
)

// StartOrSteer submits user input and waits for the loop's answer. With
// no turn running, it starts one, as StartTurn does. With one running, it
// steers the input into it: TurnStart.Steered, with that turn's id, and no
// TurnStarted. The turn's next request carries the input; InputRecorded
// says when. This is what Enter does in a chat box. Codex's
// start_or_steer_turn (core/src/codex_thread.rs) works the same way, and
// app-server's turn/start calls it.
func (s *Session) StartOrSteer(ctx context.Context, text string) (TurnStart, error) {
	return s.submitInput(ctx, &turnInput{mode: orSteer, task: regularTask{}, text: text})
}

// Steer submits user input for turn turnID, the one the client saw
// running, and only that one: it never starts a turn. With none running
// it says NoActiveTurn; with another one running, ExpectedTurnMismatch,
// and which one runs. By the time the input reaches the loop, the turn the
// user was looking at may be over, and another one running: input meant
// for one task would land in another. The client decides what to do
// instead. Codex's steer_turn takes the expected turn id the same way
// (core/src/codex_thread.rs); app-server's turn/steer requires it.
func (s *Session) Steer(ctx context.Context, text, turnID string) (TurnStart, error) {
	return s.submitInput(ctx, &turnInput{mode: steerOnly, turnID: turnID, task: regularTask{}, text: text})
}

// handleInput does what user input asks for: start a turn, or steer into
// the one running.
func (s *Session) handleInput(ctx context.Context, id string, in *turnInput) TurnStart {
	if in.mode == ifIdle {
		return s.startTask(ctx, id, in.task, in.text)
	}
	return s.steer(ctx, id, in)
}

// steer puts the input in the running turn's buffer, and answers at once:
// it writes nothing into the history, since the turn running is its only
// writer. With no turn running, StartOrSteer starts one. It checks in
// Codex's order (steer_input, core/src/session/turn_input.rs): a turn
// running, the one named, something to put in. Codex's start_or_steer
// tries steer_input first, and starts a turn only when that says
// NoActiveTurn.
func (s *Session) steer(ctx context.Context, id string, in *turnInput) TurnStart {
	a := s.active
	if a == nil {
		if in.mode == steerOnly {
			return TurnStart{NotStarted: NoActiveTurn}
		}
		return s.startTask(ctx, id, in.task, in.text)
	}
	if in.mode == steerOnly && in.turnID != a.id {
		return TurnStart{NotStarted: ExpectedTurnMismatch, Running: a.id}
	}
	if in.text == "" {
		return TurnStart{NotStarted: EmptyInput, Running: a.id}
	}
	a.pending.put(codexapi.UserMessage(in.text))
	return TurnStart{TurnID: a.id, Steered: true}
}
