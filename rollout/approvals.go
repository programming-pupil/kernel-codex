package rollout

import (
	"encoding/json"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
)

// Lesson 110: who let what run. Two event lines say so: approval_requested as the
// user is asked, with all that they were shown, and approval_resolved once it is
// decided, by them or without them. Codex writes neither (rollout/src/policy.rs):
// it can say what ran, and not that somebody agreed to it.
const (
	approvalRequested = "approval_requested"
	approvalResolved  = "approval_resolved"
)

// ApprovalLine is the payload of both.
type ApprovalLine struct {
	Type   string `json:"type"`
	TurnID string `json:"turn_id"`
	ID     string `json:"id,omitempty"` // of the question; "": nobody was asked
	CallID string `json:"call_id"`
	// Request is what it was about: of approval_requested, or if there was none.
	Request  *approval.Request `json:"request,omitempty"`
	Decision approval.Decision `json:"decision,omitempty"`
	By       approval.By       `json:"by,omitempty"`
	Note     string            `json:"note,omitempty"`
	Kept     string            `json:"kept,omitempty"` // Lesson 116
	WaitedMS int64             `json:"waited_ms,omitempty"`
	// Dropped: a rollback dropped the turn (DroppedApprovals). At is when it was
	// decided, for the line is written later.
	Dropped bool   `json:"dropped,omitempty"`
	At      string `json:"at,omitempty"`
}

// ApprovalRequested is the line that says that the user is asked about r.
func ApprovalRequested(turn, id, callID string, r approval.Request) Item {
	return Item{Type: EventMsgLine, Payload: ApprovalLine{Type: approvalRequested, TurnID: turn, ID: id, CallID: callID, Request: &r}}
}

// ApprovalResolved is the line that says what was decided about r: the question
// id, or "" if nobody was asked.
func ApprovalResolved(turn, id, callID string, r approval.Request, a approval.Answer) Item {
	l := ApprovalLine{Type: approvalResolved, TurnID: turn, ID: id, CallID: callID,
		Decision: a.Decision, By: a.By, Note: a.Note, Kept: a.Kept, WaitedMS: a.After.Milliseconds()}
	if id == "" { // no other line has it
		l.Request = &r
	}
	return Item{Type: EventMsgLine, Payload: l}
}

// Approval is what became of a call that somebody had to agree to.
type Approval struct {
	TurnID, CallID string
	Request        approval.Request
	Asked          time.Time // zero: nobody was
	Decided        time.Time // zero: nobody did, for the process ended before; the Answer is then the zero Answer
	Dropped        bool      // by a rollback, with its turn
	approval.Answer
}

// Approvals are those that lines tell of, in the order they came up.
func Approvals(lines []Line) []Approval {
	var all []Approval
	open := map[string]int{} // by the question's id
	for _, l := range lines {
		if l.Type != EventMsgLine {
			continue
		}
		var a ApprovalLine
		if json.Unmarshal(l.Payload, &a) != nil {
			continue
		}
		switch a.Type {
		case approvalRequested:
			if a.Request != nil {
				open[a.ID] = len(all)
				all = append(all, Approval{TurnID: a.TurnID, CallID: a.CallID, Request: *a.Request, Asked: l.At()})
			}
		case approvalResolved:
			i, asked := open[a.ID]
			if a.ID == "" || !asked {
				if a.Request == nil {
					continue
				}
				i = len(all)
				all = append(all, Approval{TurnID: a.TurnID, CallID: a.CallID, Request: *a.Request})
			}
			delete(open, a.ID)
			all[i].Decided, all[i].Dropped = l.At(), a.Dropped
			if at, err := time.Parse(time.RFC3339Nano, a.At); err == nil {
				all[i].Decided = at
			}
			all[i].Answer = approval.Answer{Decision: a.Decision, By: a.By, Note: a.Note, Kept: a.Kept, After: time.Duration(a.WaitedMS) * time.Millisecond}
		}
	}
	return all
}

// DroppedApprovals are the lines that keep, in what a session goes on with, what was
// decided in lines from the n-th on, which a rollback drops: the conversation goes
// back, what ran has run, and somebody let it. (As with what it cost: spend.Dropped.)
// A question that nobody had answered is not among them. One that was asked before the
// n-th line, for a script may ask when its turn is over, has its answer again.
func DroppedApprovals(lines []Line, n int) []Item {
	var its []Item
	asked := map[string]*approval.Request{} // by the question's id
	before := map[string]bool{}
	for i, l := range lines {
		var a ApprovalLine
		if l.Type != EventMsgLine || json.Unmarshal(l.Payload, &a) != nil {
			continue
		}
		switch a.Type {
		case approvalRequested:
			asked[a.ID], before[a.ID] = a.Request, i < n
		case approvalResolved:
			if i < n {
				continue
			}
			if a.Request == nil {
				a.Request = asked[a.ID]
			}
			if !before[a.ID] {
				a.Dropped = true
			}
			if a.At == "" {
				a.At = l.At().UTC().Format(time.RFC3339Nano)
			}
			its = append(its, Item{Type: EventMsgLine, Payload: a})
		}
	}
	return its
}
