package session

import (
	"context"
	"fmt"
	"time"

	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/engine"
)

// Lesson 66: a tool of the host's is called, and the turn waits for what
// it returns: DynamicToolCall goes out as an event, RespondDynamicTool
// brings the result, both under the call's id, the way a question to the
// user goes (Lesson 61), on a waitlist of its own.

// DynamicToolCall: the model called a tool of the host's (tools.Dynamic),
// and the call waits. Its ID is the turn's. The host runs the tool, and
// says how it went with RespondDynamicTool, the turn's id and CallID.
//
// Several may be open at once: the host decides which it runs side by
// side. A call is over once it is answered, or by the first of these: its
// ToolDone, or the turn's last event. The host's tool may well be running
// still; nothing here can stop it but the host, which goes by those.
type DynamicToolCall struct {
	CallID string
	dynamic.Call
	// Within is how long the call waits for the result; 0: as long as it
	// takes (Config.DynamicToolTimeout).
	Within time.Duration
	// Until is when that is over; the zero Time: never.
	Until time.Time
}

func (DynamicToolCall) isMsg() {}

// DynamicToolResponse is what the host says came of a DynamicToolCall.
type DynamicToolResponse struct {
	TurnID string // the turn that called
	CallID string // DynamicToolCall.CallID
	dynamic.Result
}

// dynamicToolOp is a DynamicToolResponse on its way to the loop, whose
// answer, on reply, says whether it was taken.
type dynamicToolOp struct {
	DynamicToolResponse
	reply chan error // room for the one answer: the loop never waits on it
}

func (dynamicToolOp) isOp() {}

// RespondDynamicTool hands r to the call that waits for it. With nil, the
// model reads r. ErrNotWaiting: nothing waits for it, and the model will
// never read it. The call had a result already, or ran out of time, or the
// turn is over; or there is no such call. A host whose tool did something
// may want to know: the model was told that it may have.
//
// Codex's Op::DynamicToolResponse returns nothing: one that comes too late
// is a line in its log ("No pending dynamic tool call found for call_id"),
// and the host takes it that all went well.
func (s *Session) RespondDynamicTool(ctx context.Context, r DynamicToolResponse) error {
	reply := make(chan error, 1)
	if err := s.send(ctx, submission{id: s.nextID(), op: dynamicToolOp{r, reply}}); err != nil {
		return err
	}
	taken, err := answer(s, reply)
	if err != nil {
		return err
	}
	return taken
}

// callHost has the host run c for the call callID, and waits: it is the
// turn's tools.Turn.Dynamic. The turn being stopped ends ctx, and the wait
// at once: whatever the host is doing, it gives the user back their turn.
// A result that came just before is taken all the same (waitlist).
//
// A tool the host took away, or put another in the place of, since the
// request that has the call: then it does not go out (hostGate). Lesson 67.
func (tc *turnContext) callHost(ctx context.Context, callID string, c dynamic.Call) (dynamic.Result, error) {
	within := tc.cfg.DynamicToolTimeout
	var until time.Time
	if within > 0 {
		until = time.Now().Add(within)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadlineCause(ctx, until, &dynamic.TimeoutError{After: within})
		defer cancel()
	}
	release := func() {}
	if tc.host != nil {
		var err error
		if release, err = tc.host.pass(c, tc.given, tc.inForce); err != nil {
			return dynamic.Result{}, fmt.Errorf("%w: %w", dynamic.ErrNotSent, err)
		}
	}
	defer release()
	sent := false
	r, err := tc.waits.dynamic.wait(ctx, callID, nil, func() {
		sent = true
		tc.emit(DynamicToolCall{CallID: callID, Call: c, Within: within, Until: until})
		release()
	})
	if err != nil && !sent {
		return r, fmt.Errorf("%w: %w", dynamic.ErrNotSent, err)
	}
	return r, err
}

// takeResult hands the host's result to the call that waits for it, or
// says why it cannot. It runs in the loop.
func (s *Session) takeResult(r DynamicToolResponse) error {
	w, err := s.waiting(r.TurnID)
	if err != nil {
		return err
	}
	return w.dynamic.answer(r.CallID, r.Result)
}

// waiting is what turn id waits for, if it is the one running, or a script
// of its may still run (Lesson 72).
func (s *Session) waiting(id string) (*waits, error) {
	if w := s.late[id]; w != nil {
		return w, nil
	}
	switch a := s.active; {
	case a == nil:
		return nil, fmt.Errorf("%w: turn %s is over", ErrNotWaiting, id)
	case a.id != id:
		return nil, fmt.Errorf("%w: turn %s is over, turn %s is running", ErrNotWaiting, id, a.id)
	default:
		return a.waits, nil
	}
}

// startWarnings hands on Config.Warnings, once, as turn id starts.
func (s *Session) startWarnings(id string) {
	for _, w := range s.warnings {
		s.deliver(Event{ID: id, Msg: TurnEvent{engine.Warning{Message: w}}})
	}
	s.warnings = nil
}
