package kcodex

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 110: before a call runs that changes something, the program that
// embeds kcodex is asked (Config.Approve), and asks its user, or whoever is to
// say. It is one function, whoever answers behind it: a line in a terminal, a
// button in a window, a rule, another model.

// What a call is that somebody has to agree to, and what they say (package
// approval).
type (
	ApprovalAnswer   = approval.Answer
	ApprovalDecision = approval.Decision
	// ApprovalResolved is the event that says what was decided about a call,
	// and by whom; ToolRefused comes in the place of ToolStarted and ToolDone,
	// if it was no.
	ApprovalResolved = engine.ApprovalResolved
	ToolRefused      = engine.ToolRefused
)

const (
	Approved           = approval.Approved
	ApprovedForSession = approval.ApprovedForSession
	ApprovedFromNowOn  = approval.ApprovedFromNowOn // Lesson 116
	Denied             = approval.Denied
	Abort              = approval.Abort
)

// ApprovalRequest is a call that waits for somebody to agree to it: which it is,
// and all there is to show of it. Text is the command, or the patch, to the
// letter: show it with Request.Shown, for a terminal hides some of what may be
// in it. Reason is the model's, and nobody has checked it.
type ApprovalRequest struct {
	SessionID, TurnID, CallID string
	approval.Request
	// Within is how long there is; 0: as long as it takes.
	Within time.Duration
}

// FreeTool says that nobody has to agree to t's calls: they change nothing
// outside the conversation (tools.Free). A tool of the program's own that does
// not say so is asked about, if Config.Approve is set.
func FreeTool(t Tool) Tool { return tools.Free(t) }

// MustTool says that no call of t runs unless somebody agreed to it: where nobody can be
// asked, or the policy is never to, it is refused (tools.Must). For a tool that sends a
// letter, say, or pays: the model may have been told to by what it read. Of a tool that says
// nothing the calls run then. Lesson 114.
func MustTool(t Tool) Tool { return tools.Must(t) }

// approver has Config.Approve asked about the calls of the turn a Run is
// reading, each in a goroutine of its own.
type approver struct {
	*openCalls
	*hostCalls // by the question's ID: that of a script may be open when its turn is over
	s          *Session
	approve    func(context.Context, ApprovalRequest) (ApprovalAnswer, error)
}

// put has the program asked. Its ctx ends once the question is closed.
func (k *approver) put(turnID string, m session.ApprovalRequested) {
	ctx, c := k.start(k.ctx, m.ID, m.Until)
	go func() {
		a, err := k.approve(ctx, ApprovalRequest{SessionID: k.s.ID(), TurnID: turnID, CallID: m.CallID, Request: m.Request, Within: m.Within})
		if ctx.Err() != nil {
			// What it says now may not be about this any more: the user pressed
			// a key for the next question.
			select {
			case <-c.over:
				return
			case <-c.cut: // a script's, and the program cannot be asked any more: it would wait for ever
				if err == nil {
					err = ctx.Err()
				}
			}
		}
		if err == nil {
			err = k.s.s.RespondApproval(context.Background(), session.ApprovalAnswer{ID: m.ID, Answer: a})
			if err == nil || !errors.Is(err, session.ErrDecision) {
				return // taken; or nobody waits any more
			}
		}
		k.note(fmt.Sprintf("Config.Approve: %v: the call does not run", err))
		_ = k.s.s.RespondApproval(context.Background(), session.ApprovalAnswer{ID: m.ID, Answer: ApprovalAnswer{Decision: Denied, By: approval.ByNobody}})
	}()
}
