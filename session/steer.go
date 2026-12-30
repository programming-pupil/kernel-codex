package session

import (
	"context"
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/userinput"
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
//
// Once the turn has taken its last look, the buffer is closed: nothing
// more goes in (finish).
//
// Lesson 14: the buffer also says when input comes in, on arrived, for a
// turn that stops waiting for its reply then (engine.Config.Preempt).
//
// Lesson 82: what the program brings waits with what the user says, and told
// makes items of the two, as they are taken; nil: only what was said is there.
type pendingInput struct {
	mu     sync.Mutex
	items  []utterance
	closed bool
	// only says that the turn goes on for what waits, and for nothing else: it has
	// answered all before (finish), and did not take this yet. Lesson 96.
	only bool
	told func([]utterance) []codexapi.Item // set before the first put

	// arrived holds a value while items wait that came in after the last
	// take, but for those put in quietly (Lesson 73). put sends it, take takes it back, both under mu: a value never
	// outlives the items it is for. If it did, the turn's next request,
	// which carries them, would be cut short for nothing.
	arrived chan struct{}

	// waiting is closed while items wait, and only then: put closes it, take
	// makes a new one, both under mu. arrived is no use to a tool that
	// sleeps: it holds one value, for one reader, the engine, and whoever
	// else took it would leave the engine waiting for a reply the user has
	// spoken over. Lesson 68.
	waiting chan struct{}
}

func newPendingInput() *pendingInput {
	return &pendingInput{arrived: make(chan struct{}, 1), waiting: make(chan struct{})}
}

// put adds it at the end, with nothing brought (putAll).
func (p *pendingInput) put(it codexapi.Item) bool { return p.putAll(utterance{Item: it}) }

// putAll adds u at the end, and says whether it could: not once the buffer
// is closed. It sends on arrived, unless a value waits there already: one
// says all there is to say.
func (p *pendingInput) putAll(u utterance) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.add(u) {
		return false
	}
	select {
	case p.arrived <- struct{}{}:
	default:
	}
	return true
}

// putQuietly is put, but the reply on its way is not cut short for it: it
// waits for that one's end. Who sleeps, or waits for a script, is woken. It
// is for what a script says (notify): the user speaks over the model, a tool
// does not. Codex makes the same difference (watch_user_input counts the
// user's input alone, core/src/session/input_queue.rs). Lesson 73.
func (p *pendingInput) putQuietly(it codexapi.Item) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.add(utterance{Item: it})
}

// add is what the two have in common. mu is held.
func (p *pendingInput) add(u utterance) bool {
	if p.closed {
		return false
	}
	p.items = append(p.items, u)
	if len(p.items) == 1 {
		close(p.waiting)
	}
	return true
}

// take returns every item, oldest first, and leaves the buffer empty, the
// value on arrived taken back too. It is the turn's Config.Pending.
func (p *pendingInput) take() []codexapi.Item {
	came := p.takeAll()
	if p.told != nil && len(came) > 0 { // it looks at the history: not under mu
		return p.told(came)
	}
	return allAfter(came, nil, false, func(string) {})
}

func (p *pendingInput) takeAll() []utterance {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.arrived:
	default:
	}
	items := p.items
	p.items, p.only = nil, false
	if len(items) > 0 {
		p.waiting = make(chan struct{})
	}
	return items
}

// waitingNow is what waits, oldest first. It goes on waiting. Lesson 96.
func (p *pendingInput) waitingNow() []utterance {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.items)
}

// goesOnForThis is only.
func (p *pendingInput) goesOnForThis() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.only
}

// came returns a channel that is closed once something waits for the turn's
// next request: closed already, if something does now. So whoever sleeps
// asks once: what came before and what comes after are one question, and
// nothing falls between the two. In Codex they are two, and their order
// matters: subscribe first, then look (subscribe_activity,
// core/src/session/input_queue.rs).
//
// The channel is for one wait. It stays closed when the items are taken:
// ask again for the next. Lesson 68.
func (p *pendingInput) came() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waiting
}

// finish is the turn's last look, before it lets go of its room and
// reports: if anything waits, it says so (false), and the turn goes on; if
// nothing does, it closes the buffer and says the turn may end (true).
// Looking and closing hold the one lock put holds, so input either comes
// before the look, and the turn takes it, or after the close, and put
// says so: none is put in a buffer nobody will take from again. Codex
// looks the same way, with the lock on its slot held (on_task_finished,
// core/src/tasks/mod.rs).
func (p *pendingInput) finish() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.items) > 0 {
		p.only = true
		return false
	}
	p.closed = true
	return true
}

// isClosed says whether the turn has taken its last look.
func (p *pendingInput) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

// inputMode is what user input asks for. Codex's TurnInputMode has the
// same, and one more (ContinueIfIdle, for core's own use).
type inputMode int

const (
	ifIdle    inputMode = iota // start a turn if none is running (StartTurn)
	orSteer                    // start one, or steer into the one running (StartOrSteer)
	steerOnly                  // steer into the turn named, and only that (Steer)
	recovery                   // go on with the turn named, the file's open one (RecoverTurn, Lesson 40)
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
	// cost a request and tell the model nothing; nor is what a program
	// brings by itself, a file the user has opened meanwhile, worth one
	// (Lesson 82): it can come with their next words.
	EmptyInput Reason = "empty input"
	// NotSteerable: the turn that runs makes the conversation short, and takes
	// nothing in: TurnStart.Running says which it is. It is over soon, and the
	// input is for the one after it: the client keeps it until then. Codex's
	// ActiveTurnNotSteerable. Lesson 95.
	NotSteerable Reason = "active turn not steerable"
)

// StartOrSteer submits user input and waits for the loop's answer. With
// no turn running, it starts one, as StartTurn does. With one running, it
// steers the input into it: TurnStart.Steered, with that turn's id, and no
// TurnStarted. The turn's next request carries the input; InputRecorded
// says when. This is what Enter does in a chat box. Codex's
// start_or_steer_turn (core/src/codex_thread.rs) works the same way, and
// app-server's turn/start calls it.
func (s *Session) StartOrSteer(ctx context.Context, text string) (TurnStart, error) {
	return s.StartOrSteerWith(ctx, text, SettingsUpdate{})
}

// StartOrSteerWith is StartOrSteer with a change of settings, u. If the
// input starts a turn, it is as StartTurnWith. If it is steered into the
// turn running, u is made right after, for the turns that start from then
// on: the turn running keeps its settings, and the input reaches its
// model. If the input goes into no turn, nothing changes. Lesson 23.
func (s *Session) StartOrSteerWith(ctx context.Context, text string, u SettingsUpdate) (TurnStart, error) {
	return s.StartOrSteerInput(ctx, userinput.Words(text), u)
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
	return s.SteerInput(ctx, userinput.Words(text), turnID)
}

// handleInput does what user input asks for: start a turn, or steer into
// the one running. A turn that has taken its last look is as good as over:
// settle waits for it first.
//
// A change of settings that comes with the input is checked first: if it
// is refused, the input is not taken either, and the error says why. If it
// is good, it is made only once the input is taken, by startTask or steer.
// Codex checks it first the same way (PreparedTurnInputSettings::prepare),
// "so rejected input leaves the thread unchanged".
func (s *Session) handleInput(ctx context.Context, id string, in *turnInput) (TurnStart, error) {
	s.settle()
	var st *Settings
	if !in.settings.IsZero() {
		checked, err := s.cfg.Load().check(in.settings)
		if err != nil {
			return TurnStart{}, err
		}
		st = &checked
	}
	if in.mode == ifIdle {
		return s.startTask(ctx, id, in.task, in.said, st), nil
	}
	if in.mode == recovery {
		return s.recoverTurn(ctx, in.turnID, st)
	}
	return s.steer(ctx, id, in, st), nil
}

// steer puts the input in the running turn's buffer, and answers at once:
// it writes nothing into the history, since the turn running is its only
// writer. With no turn running, StartOrSteer starts one. It checks in
// Codex's order (steer_input, core/src/session/turn_input.rs): a turn
// running, the one named, something to put in. Codex's start_or_steer
// tries steer_input first, and starts a turn only when that says
// NoActiveTurn.
//
// Settings st, if not nil, are put in force once the input is in: for the
// turns after this one. The turn running keeps the settings it started
// with; the input steered in reaches its model, not the new one. Codex's
// apply_steered does the same: "The active turn keeps its existing
// context; subsequent turns see the update."
func (s *Session) steer(ctx context.Context, id string, in *turnInput, st *Settings) TurnStart {
	a := s.active
	if a == nil {
		if in.mode == steerOnly {
			return TurnStart{NotStarted: NoActiveTurn}
		}
		return s.startTask(ctx, id, in.task, in.said, st)
	}
	if in.mode == steerOnly && in.turnID != a.id {
		return TurnStart{NotStarted: ExpectedTurnMismatch, Running: a.id}
	}
	if a.task.kind() == kindCompact {
		return TurnStart{NotStarted: NotSteerable, Running: a.id}
	}
	if len(in.said.Content) == 0 {
		return TurnStart{NotStarted: EmptyInput, Running: a.id}
	}
	if !a.pending.putAll(in.said) {
		// The turn took its last look since settle did: it is over, but
		// for its report. Wait for that, then this input comes to an idle
		// session.
		s.settle()
		return s.steer(ctx, id, in, st)
	}
	// If the model waits for an answer of the user's, this is what they say
	// instead: the turn goes on, and its next request carries it. It is in
	// the buffer by now: the other way round, that request could go without
	// it. In Codex the question stays open, and the message waits behind
	// it. Lesson 61. The answer to a question the model did not wait for
	// is not that: it says nothing of the one it waits for (Lesson 62).
	if _, ok := userinput.Replies(in.said.Content); !ok {
		a.waits.questions.dismiss(ask.ErrNewInput)
	}
	if st != nil {
		s.apply(id, *st)
	}
	return TurnStart{TurnID: a.id, Steered: true}
}

// settle closes the books on the turn in the slot, if it has taken its
// last look: then all it has left to do is let go of its room and report,
// and the loop waits for that. It is a short wait, as abortTurn's is, and
// the answer to the input is true when it comes: the turn is over. Codex
// waits for nothing here: its steer_input finds no task in the slot, and
// start_or_steer starts a new turn (core/src/session/turn_input.rs).
func (s *Session) settle() {
	a := s.active
	if a == nil || !a.pending.isClosed() {
		return
	}
	if r, ok := s.waitTurn(a.id, 0); ok {
		s.finishTurn(r)
	}
}
