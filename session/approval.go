package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 110: the user is asked before a call runs that changes something.
// It goes as a question of the model's does (Lesson 61): an event goes out,
// ApprovalRequested, and an operation brings the answer (RespondApproval); the
// call waits in its own goroutine, so the loop is free for that, or for an
// Interrupt. What the answer was is told to everybody, engine.ApprovalResolved, and
// written to the session's file: who let a command run is worth knowing later.
// Codex tells of the request alone, and writes neither down (rollout/src/
// policy.rs).

// Approvals says whether anybody is asked.
type Approvals int

const (
	// ApprovalsOff: every call runs, and nobody is asked.
	ApprovalsOff Approvals = iota
	// ApprovalsAsk: the client is, and it answers: ApprovalRequested.
	ApprovalsAsk
	// ApprovalsNobody: somebody would have to be, and nobody is there. What
	// must be agreed to does not run.
	ApprovalsNobody
)

// ApprovalRequested: a call waits to be agreed to. Its ID is the turn's that
// the call belongs to, which may be over, if a script made the call and runs
// on. The client shows the Request (Request.Shown), and answers with
// RespondApproval and ID.
//
// It is over once an engine.ApprovalResolved has its ID, whoever said so. One is
// open at a time: the others stand in line, in the order the calls came in.
type ApprovalRequested struct {
	ID     string // of this question: no other in the session has it, though it be about the same call
	CallID string
	approval.Request
	// Within is how long the call waits; 0: as long as it takes. Until is
	// when that is over; the zero Time: never.
	Within time.Duration
	Until  time.Time
}

func (ApprovalRequested) isMsg() {}

// ApprovalAnswer is what came of an ApprovalRequested. By may be left out: it is
// the user then. A client that could not ask them says approval.ByNobody, with
// Denied. Any other By is the session's to say.
type ApprovalAnswer struct {
	ID string // ApprovalRequested.ID
	approval.Answer
}

// approvalOp is an ApprovalAnswer on its way to the loop.
type approvalOp struct {
	ApprovalAnswer
	reply chan error // room for the one answer: the loop never waits on it
}

func (approvalOp) isOp() {}

// RespondApproval hands the user's answer to the call that waits for it. With
// nil, it was taken: approved, the call runs; denied, it never does; with
// approval.Abort, it does not, and the turn is stopped as by an Interrupt, or,
// if the call is a script's whose turn is over, the scripts are.
//
// ErrNotWaiting: the call does not wait for it any more, or never did, and
// nothing came of the answer. ErrDecision: it is no answer; the call waits on.
func (s *Session) RespondApproval(ctx context.Context, a ApprovalAnswer) error {
	reply := make(chan error, 1)
	if err := s.send(ctx, submission{id: s.nextID(), op: approvalOp{a, reply}}); err != nil {
		return err
	}
	taken, err := answer(s, reply)
	if err != nil {
		return err
	}
	return taken
}

// ErrDecision: an answer has none of the approval package's decisions, or
// approves for the session what cannot be.
var ErrDecision = errors.New("session: that is no answer to whether a call may run")

// consents is what the session knows of what its user agreed to. It belongs to
// the session, not to a turn: a script of a turn that is over may have to ask
// (Lesson 72), and "from now on" is for the turns to come.
//
// It is gone when the session is closed. Whoever resumes it is asked again: they
// may be somebody else, days later, and nothing on the screen says what was
// agreed to then. So is Codex's; what is to hold for good is a rule, and goes
// to a file where the user can read it (Config.Remember, Lesson 116).
type consents struct {
	open waitlist[approval.Answer]
	line line

	mu      sync.Mutex
	n       int                    // the questions so far
	asked   ApprovalRequested      // the one that is open, if ID is not ""
	turn    string                 // whose it is
	under   string                 // the permissions it is asked under
	profile string                 // those of the turn that started last: Lesson 119
	allowed map[string]bool        // the keys agreed to for the session
	agreed  []approval.Request     // and what was: to tell the user what is not the same any more
	held    map[string]*standstill // by the script's call
}

// standstill is how long a script stood still because the user was asked about its
// calls.
type standstill struct {
	total time.Duration
	open  int
	since time.Time     // if open > 0
	free  chan struct{} // closed once open is 0
}

// approve is engine.Config.Approve.
func (tc *turnContext) approve(_ context.Context, call codexapi.Item, r approval.Request) func(context.Context) (bool, string) {
	decided := func(a approval.Answer) func(context.Context) (bool, string) {
		return func(context.Context) (bool, string) {
			tc.resolved(engine.ApprovalResolved{CallID: call.CallID, Request: r, Answer: a})
			return a.Decision.Allows(), a.Refusal(r)
		}
	}
	keep, noKeep := r.Keep, r.NoKeep // for whoever is asked: of what nobody is, there is nothing to say
	if tc.cfg.Remember == nil {
		keep = nil // a program's own tool may say what to keep, and there is no place for it
	}
	r.Keep, r.NoKeep = nil, ""
	never := tc.cfg.Settings().Approval == ApprovalNever
	switch {
	// Lesson 118. With ApprovalsOff whoever could be asked has said yes to everything beforehand: to what a patch
	// writes beyond the permissions too (Lesson 119). Were that one turned away, the model would write the same file with
	// a command, which nobody stops, and nobody would see the diff. What nobody can agree to stays shut.
	case r.Need == approval.Forbidden && len(r.Shut) > 0, tc.cfg.Approvals == ApprovalsOff && len(r.Shut) > 0:
		return decided(approval.Answer{Decision: approval.Denied, By: approval.ByPermissions})
	case r.Need == approval.Forbidden: // Lesson 115
		return decided(approval.Answer{Decision: approval.Denied, By: approval.ByRule})
	case tc.cfg.Approvals == ApprovalsOff:
		if r.Need == approval.Must && len(r.Rules) > 0 { // a rule has a person asked, and none is, ever
			return decided(approval.Answer{Decision: approval.Denied, By: approval.ByPolicy})
		}
		return nil
	case r.Need == approval.Free: // Lesson 111
		by := approval.ByReadOnly
		if len(r.Rules) > 0 { // Lesson 115
			by = approval.ByRule
		}
		tc.resolved(engine.ApprovalResolved{CallID: call.CallID, Request: r, Answer: approval.Answer{Decision: approval.Approved, By: by}})
		return nil
	case tc.approvals.covers(r):
		tc.resolved(engine.ApprovalResolved{CallID: call.CallID, Request: r, Answer: approval.Answer{Decision: approval.Approved, By: approval.BySession}})
		return nil
	case (never || tc.cfg.Approvals == ApprovalsNobody) && r.Need == approval.Ask:
		return nil
	case never:
		r.Origins = tc.origins(r) // Lesson 114: whoever reads the log wants to know it too
		return decided(approval.Answer{Decision: approval.Denied, By: approval.ByPolicy})
	case tc.cfg.Approvals == ApprovalsNobody:
		r.Origins = tc.origins(r)
		return decided(approval.Answer{Decision: approval.Denied, By: approval.ByNobody})
	}
	r.Keep, r.NoKeep = keep, noKeep
	at := tc.approvals.line.stand()
	return func(ctx context.Context) (bool, string) {
		defer at.leave()
		a := tc.askApproval(ctx, call, r, at)
		return a.Decision.Allows(), a.Refusal(r)
	}
}

// askApproval asks the user about r, once it is its turn, and waits.
func (tc *turnContext) askApproval(ctx context.Context, call codexapi.Item, r approval.Request, at *spot) approval.Answer {
	stopped := ctx
	p := tc.approvals
	defer p.holdUp(r.Script)() // while it stands in line too
	select {
	case <-at.first:
	case <-ctx.Done():
	}
	if ctx.Err() == nil && p.covers(r) { // agreed to while it stood in line
		a := approval.Answer{Decision: approval.Approved, By: approval.BySession}
		tc.resolved(engine.ApprovalResolved{CallID: call.CallID, Request: r, Answer: a})
		return a
	}
	if ctx.Err() == nil { // and so here, from now on: Lesson 116
		if hits := tc.keptBy(r); hits != nil {
			r.Rules, r.Keep, r.NoKeep = hits, nil, ""
			a := approval.Answer{Decision: approval.Approved, By: approval.ByRule}
			tc.resolved(engine.ApprovalResolved{CallID: call.CallID, Request: r, Answer: a})
			return a
		}
	}
	r = p.since(r)
	if r.Origins = tc.origins(r); len(r.Origins) > 0 && len(r.Keep) > 0 { // Lesson 114
		r.Keep, r.NoKeep = nil, notTheirs
	}
	within := tc.cfg.ApprovalTimeout
	var until time.Time
	start := time.Now() // the time runs from when they see it
	if within > 0 {
		until = start.Add(within)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, until)
		defer cancel()
	}
	id := p.number(call.CallID)
	told := false
	a, err := p.open.wait(ctx, id, func(a approval.Answer) (approval.Answer, error) { return a, check(a, r) },
		func() {
			told = true
			q := ApprovalRequested{ID: id, CallID: call.CallID, Request: r, Within: within, Until: until}
			p.shows(tc.id, tc.cfg.Permissions.Called(), q)
			tc.persist(rollout.ApprovalRequested(tc.id, id, call.CallID, r))
			tc.emit(q)
		})
	p.shows("", "", ApprovalRequested{})
	switch {
	case err == nil:
	case !told: // it stood in line as the turn was stopped: nothing was asked, or decided
		return approval.Answer{Decision: approval.Abort, By: approval.ByStop}
	case stopped.Err() != nil:
		a = approval.Answer{Decision: approval.Abort, By: approval.ByStop}
	default:
		a = approval.Answer{Decision: approval.Denied, By: approval.ByTimeout}
	}
	a.After = time.Since(start)
	if a.Decision == approval.ApprovedFromNowOn { // before the one behind it is looked at
		a = tc.keep(a, r, call.CallID)
	}
	tc.resolved(engine.ApprovalResolved{ID: id, CallID: call.CallID, Request: r, Answer: a})
	if a.Decision == approval.Abort {
		// The loop stops the turn next (takeApproval). Until then this call
		// keeps its place: the one after it would be asked about, or run.
		<-stopped.Done()
	}
	return a
}

// check says what is wrong with an answer to r.
func check(a approval.Answer, r approval.Request) error {
	if a.By != approval.ByUser && a.By != approval.BySession && (a.By != approval.ByNobody || a.Decision != approval.Denied) {
		return fmt.Errorf("%w: %q by %q", ErrDecision, a.Decision, a.By)
	}
	switch a.Decision {
	case approval.Approved, approval.Denied, approval.Abort:
		return nil
	case approval.ApprovedForSession:
		if r.Keys() == nil {
			return fmt.Errorf("%w: %s cannot be approved from now on, only each time", ErrDecision, r.Tool)
		}
		return nil
	case approval.ApprovedFromNowOn: // Lesson 116
		if len(r.Keep) == 0 {
			return fmt.Errorf("%w: %s cannot be approved from now on, for good", ErrDecision, r.Tool)
		}
		return nil
	}
	return fmt.Errorf("%w: %q", ErrDecision, a.Decision)
}

// resolved tells what was decided, and writes it down.
func (tc *turnContext) resolved(m engine.ApprovalResolved) {
	tc.persist(rollout.ApprovalResolved(tc.id, m.ID, m.CallID, m.Request, m.Answer))
	tc.emit(TurnEvent{m})
}

// covers says whether the user agreed to all of r before, for the session.
func (p *consents) covers(r approval.Request) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	keys := r.Keys()
	return len(keys) > 0 && !slices.ContainsFunc(keys, func(k string) bool { return !p.allowed[k] })
}

// since is r; if it is what the user agreed to for the session, but for a file
// it runs, it says so.
func (p *consents) since(r approval.Request) approval.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(r.Changed) > 0 {
		return r
	}
	for _, o := range slices.Backward(p.agreed) {
		o.Need = r.Need
		if now := r.Since(o); len(now.Changed) > 0 {
			return now
		}
	}
	return r
}

// number gives a question about a call its ID.
func (p *consents) number(callID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return fmt.Sprintf("%s#%d", callID, p.n)
}

// shows notes which question is open, whose it is, and the permissions it is asked under.
func (p *consents) shows(turn, under string, q ApprovalRequested) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.turn, p.under, p.asked = turn, under, q
}

// goBy says under which permissions a turn starts. If those are others than before, what the user agreed to for
// the session is over: they said so of a command while it could do what it could do then, and may have tightened
// them because of it. What they said yes to from now on (Config.Remember) stands in a file of theirs, and holds, as
// their Rules do: that is said of the command, and not of a session. Lesson 119.
func (p *consents) goBy(permissions string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.profile != permissions {
		p.profile, p.allowed, p.agreed = permissions, nil, nil
	}
}

// holdUp notes that a script, if it is one, stands still from now on, for a call of
// its own is asked about; the func it returns, that it need not any more.
func (p *consents) holdUp(script string) (done func()) {
	if script == "" {
		return func() {}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.held[script]
	if h == nil {
		if p.held == nil {
			p.held = map[string]*standstill{}
		}
		h = &standstill{}
		p.held[script] = h
	}
	if h.open++; h.open == 1 {
		h.since, h.free = time.Now(), make(chan struct{})
	}
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if h.open--; h.open == 0 {
			h.total += time.Since(h.since)
			close(h.free)
		}
	}
}

// heldUp is tools.Turn.Held.
func (p *consents) heldUp(script string) (total time.Duration, asking <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.held[script]
	if h == nil {
		return 0, nil
	}
	if h.open == 0 {
		return h.total, nil
	}
	return h.total + time.Since(h.since), h.free
}

// line is where the calls stand that somebody is to be asked about: one is, and
// those behind it wait. A person reads one at a time; the time each has runs from
// when it is their turn, not while another is on the screen; "from now on", said of
// the first, may cover the next; and after "no, and stop" there is no next.
type line struct {
	mu     sync.Mutex
	places []*spot
}

type spot struct {
	line  *line
	first chan struct{} // closed once it is this one's turn
}

// stand is a spot at the end of the line. Whoever has it leaves, sooner or later.
func (l *line) stand() *spot {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := &spot{l, make(chan struct{})}
	if l.places = append(l.places, p); len(l.places) == 1 {
		close(p.first)
	}
	return p
}

func (p *spot) leave() {
	l := p.line
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.Index(l.places, p)
	l.places = slices.Delete(l.places, i, i+1)
	if i == 0 && len(l.places) > 0 {
		close(l.places[0].first)
	}
}

// takeApproval hands the user's answer to the call that waits for it. It runs in
// the loop. "From now on" is remembered in the same step.
func (s *Session) takeApproval(op ApprovalAnswer) (turn string, err error) {
	p := s.approvals
	if op.By == approval.BySession {
		return "", fmt.Errorf("%w: %q by %q", ErrDecision, op.Decision, op.By)
	}
	op.By, op.After, op.Kept = cmp.Or(op.By, approval.ByUser), 0, ""
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.open.answer(op.ID, op.Answer); err != nil {
		return "", err
	}
	turn, r := p.turn, p.asked.Request
	if op.Decision != approval.ApprovedForSession || p.under != p.profile { // a script of a turn before asked
		return turn, nil
	}
	if p.allowed == nil {
		p.allowed = map[string]bool{}
	}
	for _, k := range r.Keys() {
		p.allowed[k] = true
	}
	p.agreed = append(p.agreed, r)
	return turn, nil
}

// respondApproval is takeApproval, and what follows if the user said to stop.
func (s *Session) respondApproval(op approvalOp) {
	turn, err := s.takeApproval(op.ApprovalAnswer)
	op.reply <- err
	switch {
	case err != nil || op.Decision != approval.Abort:
	case s.active != nil && s.active.id == turn:
		s.abortTurn(Interrupted)
	default:
		s.stopScripts() // a script's call, whose turn is over
	}
}

// OpenApproval is the question whether a call may run that waits for an answer, if
// one does: for a client that comes when the event has gone by.
func (s *Session) OpenApproval() (q ApprovalRequested, open bool) {
	p := s.approvals
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked, p.asked.ID != ""
}

// notRun is what the model reads of the call callID, which the session's file
// leaves without a result, if that is because nobody agreed to it: "aborted"
// would leave open what of it was done, and the model would look for it. "": the
// call ran, or began to, or nothing is known of it.
func notRun(all []rollout.Approval, callID string) string {
	for _, a := range slices.Backward(all) {
		switch {
		case a.Decision.Allows():
		case a.CallID == callID:
			return a.Refusal(a.Request)
		case a.Request.Script == callID && a.Decided.IsZero():
			return "aborted: a call this script had made waited for somebody to agree to it, and did not run. What the script did before is done"
		}
		if a.CallID == callID {
			return ""
		}
	}
	return ""
}
