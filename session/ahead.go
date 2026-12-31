package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 104: the summary is written while the turn goes on. To write one takes 2
// to 13 seconds (gpt-6-luna, 2026-12-31), and at the line the user waits for it. Begun some way
// before the line, it is there by the time it is needed, and nobody waits.
//
// What it is written of is the conversation as far as the server has read it. All that comes
// after that, while it is being written, stays as it is, word for word, and goes after it.
// Nothing is lost by that: asked twelve things about a conversation, the model had 11, 11, 11,
// 10 and 10 of them right with such a summary and what came after it, and 10, 10, 11, 10 and 8
// with a summary of all of it. What it had been told of since, and that was not so any more,
// it had right 15 times out of 15.
//
// Codex has it too, for what the server makes only, and turned off: core/src/session/
// async_compaction.rs.

// draft is a summary, or what the server makes in its place, that is written on the side.
type draft struct {
	// window and n are what it is of: the first n items of the conversation, as it was made
	// short for the window-th time. A conversation only grows, until it is made short once
	// more; so as long as window is the same, they are the same n. What tools returned may
	// have been made shorter meanwhile (Lesson 101): it is the same still.
	window int64
	n      int
	by     rollout.SealedBy // who writes it
	// idle: it was begun because nobody was there, and not because the line was near; and cost is
	// about what it cost, in tokens of new input. Lesson 105.
	idle bool
	cost float64
	// answered: the turn is over, and the model is given its answer, too, with which it ends. That is
	// not among the first n items: it stays as it is, below the summary. Without it the last
	// thing there is what the user asked, and a model answers that (compact.Settled). Lesson 105.
	answered bool
	began    time.Time
	stop     context.CancelFunc

	done chan struct{} // closed once it is over; the rest is there from then on
	took time.Duration
	in   standIn
	used *codexapi.Usage // what the server counted of the last request for it. Lesson 105
	err  error           // why there is none
}

func (d *draft) over() bool {
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

// ahead is the session's draft. There is one at a time, and one for each time the conversation
// was made short, whatever becomes of it: if it fails, the conversation is made short at the
// line, with the user waiting, as if there had been none. To try again would be to pay for the
// whole conversation once more, each time something is wrong with the server.
//
// It is the session's, and not the turn's that began it. The user stops a turn because it does
// the wrong thing; the conversation is as long as before, and the next turn needs the summary
// as much.
type ahead struct {
	mu     sync.Mutex
	job    *draft // nil: there is none, or it was put to use, or was of no use
	last   int64  // the window of the last one there was near the line, and 1; 0: there was none yet
	closed bool
	wg     sync.WaitGroup
}

// begin has write write d, on the side, unless the session is over.
func (a *ahead) begin(d *draft, write func(context.Context) (standIn, error)) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	ctx, stop := context.WithCancel(context.Background()) // not the turn's: that may be stopped
	d.stop, d.done, d.began = stop, make(chan struct{}), time.Now()
	if a.job != nil {
		a.job.stop()
	}
	if a.job = d; !d.idle { // one that failed while nobody was there is no reason to have them wait at the line
		a.last = d.window + 1
	}
	a.wg.Add(1) // under mu: never once close has begun to wait
	go func() {
		defer a.wg.Done()
		defer stop()
		d.in, d.err = write(ctx)
		d.took = time.Since(d.began)
		close(d.done)
	}()
	return true
}

// had says whether there was one for window, begun because the line was near.
func (a *ahead) had(window int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.last == window+1
}

// of is the one for window; nil: there is none.
func (a *ahead) of(window int64) *draft {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job == nil || a.job.window != window {
		return nil
	}
	return a.job
}

// drop lets go of the draft there is, and stops it, if it is still being written. It returns
// that one; nil: there was none.
func (a *ahead) drop() *draft { return a.dropIf(func(*draft) bool { return true }) }

// dropIf is drop, if there is one and ok says so.
func (a *ahead) dropIf(ok func(*draft) bool) *draft {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job == nil || !ok(a.job) {
		return nil
	}
	d := a.job
	if a.job = nil; d != nil {
		d.stop()
	}
	return d
}

// close is drop, for good.
func (a *ahead) close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.drop()
}

// wait waits, after close, until nothing is written any more: until then there may be a
// request to be booked, for one that was stopped is paid for too (Lesson 89).
func (a *ahead) wait() { a.wg.Wait() }

// Why a draft is of no use, though it was written.
var (
	errSavesLittle = errors.New("with all that came since, the conversation would not be much shorter")
	errMadeHere    = errors.New("the server has made the conversation short itself meanwhile")
	errNotAnyones  = errors.New("the server made it, and it is not sure that this model can open it")
	errOvertaken   = errors.New("the conversation was made short without it")
)

// worthIt is by how many tokens the conversation has to get shorter for a summary to be written
// ahead, and put in: by a quarter of what the line is at. A summary of little is paid for in
// full, and the next one is due soon.
func worthIt(line compact.Line) int64 { return line.At / 4 }

// writeAhead has the summary begun, on the side, if it is time for that: l, a look at the turn's
// next request, says that it is near the line. It goes on by itself, and the turn does not
// wait. If it is not to be, nothing happens, and nobody is told: then the conversation is made
// short once the line is there.
//
// What it is written of ends where the last request did that had an answer. The server has that
// in its cache, so it is cheap; each call in it has its output; and what the model did after
// that, which is what it is at right now, it will have before it as it was.
func (tc *turnContext) writeAhead(m models.Info, l look, over bool) {
	s := &tc.short
	if !l.near || s.refused != nil || tc.ahead.had(tc.window) || tc.ahead.of(tc.window) != nil {
		return // there is one from while nobody was there: if it is of no use by now, it goes first (Lesson 105)
	}
	last, _ := tc.last.get()
	read, items := tc.last.read(), tc.history.ForPrompt()
	if read.items == 0 || read.items > len(items) {
		return // the server has answered nothing yet; or the turn was left behind
	}
	if kept, beside := tc.last.sent(); tc.cfg.cold(last.by, kept, beside, tc.req) {
		// Lesson 105: the turn's own request has it read as new, whatever is done. Side by side
		// with that, this one would be paid in full, too; after it, it costs a tenth or less.
		return
	}
	old := items[:read.items]
	if !compact.Worth(old) || !over && compact.Open(old) {
		return // or there is nothing done yet for what they said: after the next step there is (Lesson 105)
	}
	size := read.size(old, tc.req, m.UsableContextWindow())
	least := worthIt(tc.cfg.AutoCompact.Line(m))
	// first is what the conversation came to when it was made short last, by the server's own
	// count. If that was not much less than now, neither will this be.
	if size.Total()-max(last.first, tc.least(m, old, false).size.Total()) < least {
		return
	}
	if o, p, _, _ := tc.old(l); o.asCounted(p.Spares, last, 0) >= least {
		return // at the line, old outputs are made short, and that is enough (Lesson 101)
	}
	if k := tc.cfg.Limits; k != nil && !k.RoomBeside(m.Slug, size.Total(), time.Now()) {
		return // the turn needs what is left
	}
	d := &draft{n: read.items, answered: over, cost: tc.bet(m, read, nil, size.Total()).Costs()}
	if tc.onTheSide(m, d, size) {
		tc.emit(TurnEvent{engine.CompactingAhead{Size: size, Line: l.at}})
	}
}

// onTheSide has d begun, a summary of the first d.n items, for m to write; size is about how big
// the request is. false: it cannot be.
func (tc *turnContext) onTheSide(m models.Info, d *draft, size tokencount.Size) bool {
	items := tc.history.ForPrompt()
	if d.answered {
		items = compact.Settled(items) // what they said last may have none: they stopped the turn
		d.n = min(d.n, len(items))
	} else {
		items = items[:d.n]
	}
	old := items[:d.n]
	if !compact.Worth(old) {
		return false
	}
	cfg, input := tc.summaryRequest(items)
	cfg.AccessProgram = tc.asks
	ask := compact.Request{Prompt: tc.cfg.CompactPrompt}
	sq := newSqueeze(m, input, tc.req.beside(), ask, size)
	if sq.room > 0 {
		return false // it does not fit; at the line it is made to (Lesson 97)
	}
	byServer, why := tc.serverMay(tc, &shortening{}, sq)
	if why != nil {
		return false
	}
	side, letGo := model.Aside(cfg.Model)
	cfg.Model = side
	what := spend.Ahead
	if d.idle { // Lesson 105
		what = spend.Idle
		kept, _ := tc.last.sent()
		cfg.Model = inTime{side, d, func() bool { return tc.cfg.left(kept) > 0 }}
	}
	cfg.Billed = func(b engine.Bill) {
		d.used = b.Usage
		tc.billed(what, b, size)
	}
	cfg.Notify = nil // nobody waits for it: it is not said how it gets on
	d.window, d.by = tc.window, rollout.SealedBy{Model: cfg.ModelName, CompHash: m.CompHash, Provider: tc.cfg.provider()}
	began := tc.ahead.begin(d, func(ctx context.Context) (in standIn, err error) {
		defer letGo()
		if byServer {
			in.sealed, err = tc.serverMakes(ctx, cfg, &shortening{}, input)
			if err != nil && ctx.Err() == nil {
				if _, never := instead(err); never {
					tc.unsealed.add(cfg.ModelName) // at the line, it is not asked in vain once more
				}
			}
			return in, err
		}
		reply, _, err := engine.Ask(ctx, cfg, 0, append(input[:len(input):len(input)], ask.Message(nil)))
		if err != nil {
			return in, err
		}
		summary, none := ask.Summary(reply)
		if none != nil {
			return in, none
		}
		in.summary = summary
		if d.idle {
			in.summary += compact.Told(old)
		}
		return in, nil
	})
	if !began {
		letGo()
	}
	return began
}

// readyNext is writeAhead once the turn has its answer, for the next: the user is likely to
// need longer to say something than the model does to write it. The line may have been passed by
// that answer, and then the next turn would have had to wait. Not if there is no next turn, by
// what the program says (Config.OneTurn).
func (tc *turnContext) readyNext(ctx context.Context) {
	if tc.cfg.OneTurn || ctx.Err() != nil || len(tc.pending.waitingNow()) > 0 {
		return
	}
	m := tc.cfg.model()
	line := tc.cfg.AutoCompact.Line(m)
	if line.Ahead == 0 {
		return
	}
	size := tc.size(m, nil)
	last, _ := tc.last.get()
	l := look{now: inRequest{size: size}, near: line.Nears(size.Total(), last.first)}
	l.counted, l.at = line.Passed(size.Total(), last.first)
	tc.writeAhead(m, l, true)
}

// readyAhead says whether there is a draft to be put in now, for l, a look at the turn's next
// request. One that failed is let go of here.
func (tc *turnContext) readyAhead(l look) bool {
	d := tc.ahead.of(tc.window)
	if d == nil || !d.over() {
		return false
	}
	if d.err != nil {
		tc.noAhead(d, d.err)
		return false
	}
	return l.near
}

// noAhead lets go of d, which is of no use, for why.
func (tc *turnContext) noAhead(d *draft, why error) {
	tc.ahead.drop()
	tc.emit(TurnEvent{engine.AheadDropped{Err: why, Took: d.took, Written: d.err == nil}})
}

// fromAhead makes the conversation short with what was written on the side, for l, a look at
// the turn's next request, which is m's. If now, the turn does not go on as it is: then it
// waits for one that is still being written. It was begun before, so it is there before any
// that is begun now. false: there is none, or it is of no use, and the conversation is what it
// was. With an error, the turn was stopped; the draft is still there.
func (tc *turnContext) fromAhead(ctx context.Context, m models.Info, how *shortening, l look, now bool) (done bool, err error) {
	d := tc.ahead.of(tc.window)
	if d == nil || !now && !d.over() {
		return false, nil
	}
	from := time.Now()
	if !d.over() {
		tc.emit(TurnEvent{engine.Compacting{Phase: how.phase, Size: l.now.size, Counted: l.counted, Line: l.at, Ahead: true}})
		select {
		case <-d.done:
		case <-ctx.Done():
			return false, context.Cause(ctx)
		}
	}
	if d.err != nil {
		tc.noAhead(d, d.err)
		return false, nil
	}
	items, whole := tc.history.ForPrompt(), tc.whole.ForPrompt()
	if ctx.Err() != nil {
		return false, context.Cause(ctx) // left behind, maybe, and nothing was read (turnHistory.ForPrompt)
	}
	came := since(whole[d.n : len(items)-how.fresh-how.since])
	ev := engine.Compacted{Phase: how.phase, Ahead: &engine.Ahead{Took: d.took, Waited: time.Since(from), Kept: len(came)}}
	if d.by.Model != m.Slug {
		ev.Ahead.By = d.by.Model
	}
	if d.in.sealed != nil {
		if tc.inWords.Load() || tc.cfg.opens(m, d.by) != doesOpen {
			tc.noAhead(d, errNotAnyones)
			return false, nil
		}
		ev.Sealed = &engine.SealedFor{Model: d.by.Model, CompHash: d.by.CompHash}
	}
	if sealedIn(came) {
		tc.noAhead(d, errMadeHere)
		return false, nil
	}
	kept, _ := tc.last.sent()
	ev.Ahead.Idle, ev.Ahead.Cold, ev.Ahead.Away = d.idle, tc.coldAhead(m), tc.cfg.since(kept.Read) // Lesson 105
	if how.phase != engine.Asked && !ev.Ahead.Cold {
		how.saves = worthIt(tc.cfg.AutoCompact.Line(m))
	}
	err = tc.putIn(ctx, how, items, tc.asRead(items[:d.n]), came, d.in, tc.dropped, ev)
	how.saves = 0
	if errors.Is(err, ErrNotShorter) || errors.Is(err, errSavesLittle) {
		tc.noAhead(d, err)
		return false, nil
	}
	return err == nil, err
}

// since is items, what came after the part that was summed up, as it goes after the summary.
// What was said and done is there, word for word. What is not:
//
//   - What the model is told of how things are, and which tools there are. It was told that as
//     one who knew what it had been told before, and only what was another since. That is
//     gone; so it is told all of it anew, as after any summary, and as it is by now.
//   - What it thought. That is for the server that made it, which made it of a conversation
//     that is not this one any more. OpenAI's takes it (2026-12-31, once), and says of its
//     models from gpt-6.2 on that it leaves it out in this case. Codex leaves it out since
//     pull request 68315, December 2026.
//   - The effort it was asked with (Lesson 24): the request has the one of now at its top.
func since(items []codexapi.Item) []codexapi.Item {
	out := slices.DeleteFunc(declared.Without(items), func(it codexapi.Item) bool {
		k, _ := fragment.KindOf(it)
		return isSealedThought(it) || it.Type == "configuration_update" || slices.Contains(worldKinds, k) ||
			k == fragment.ContextReminder || k == fragment.ContextRoom // of the conversation as it was (Lesson 106)
	})
	for i, it := range out {
		if it.IsToolCall() {
			out[i].ID = "" // the server knows it by the thought before it
		}
	}
	return out
}

// begunIn is s without what a call in items started: the model has that call before it.
func begunIn(items []codexapi.Item, s worldstate.Started) worldstate.Started {
	calls := map[string]string{}
	for _, it := range items {
		switch name := calls[it.CallID]; {
		case it.IsToolCall():
			calls[it.CallID] = it.QualifiedName()
		case name == "exec_command":
			s.Commands = slices.DeleteFunc(s.Commands, func(c worldstate.StartedCommand) bool {
				return slices.Contains(strings.Split(it.Result().String(), "\n"), unifiedexec.RunsOn(c.ID))
			})
		case name == "exec":
			id, runs := tools.StillRuns(it.Result().String())
			s.Scripts = slices.DeleteFunc(s.Scripts, func(c worldstate.StartedScript) bool { return runs && c.Cell == id })
		}
	}
	return s
}

// size is about how big a request is that has old for its history, which is what the server
// has read; r is what it had for tools.
func (l lastRead) size(old []codexapi.Item, r *requestTools, window int64) tokencount.Size {
	if l.tokens > 0 {
		return tokencount.Size{Counted: l.tokens, Window: window}
	}
	return lastTurn{}.size(0, old, r, window)
}
