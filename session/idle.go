package session

import (
	"context"
	"errors"
	"time"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 105: what a session does while nobody is there.
//
// The turn is over, and the user has gone to lunch. After half an hour the server may drop the
// conversation from its cache, and whatever they say when they are back has all of it read as
// new. So shortly before, the session looks whether a summary is worth it (compact.Bet), and has
// one written, while to read the conversation costs little. It is kept, and changes nothing: if
// they are back in time, they go on from the conversation as it is, word for word. If they are
// not, it takes its place before the first request (coldAhead).
//
// All of this is the loop's. The timer is one of the things it waits for, so there is no
// goroutine to stop, and nothing can happen between the look and what comes of it.

// rest is what the loop knows of the time in which nobody says anything.
type rest struct {
	timer *time.Timer // nil: it was never needed
	// seen is the conversation as it was when it was looked at last. It is looked at once: what
	// was not worth it, or failed, is not tried again until there is more of it.
	seen extent
	// job is the summary being written, for the loop to hear when it is there; nil: none is.
	job *draft
}

// extent is as much of a conversation as the server has read: one that was made short is another.
type extent struct {
	window int64
	items  int
}

func (s *Session) extent() extent { return extent{s.window, s.lastRead.items} }

// glance is how long the loop waits at a time, at most, before it looks at the clock again. A
// timer stands still while the computer sleeps, and would go off an hour of closed lid too late.
const glance = time.Minute

// quiet says that nobody is at work in the session, so that what is for when nobody is there can
// be done: a summary (Lesson 105), later on more. It is not said that nobody is there: how long it
// has been quiet, the caller has to ask.
//
// A turn is work, also one that waits for the user's answer or their approval; so is a command
// they typed, which runs beside a turn that is over, and a warmup, for that is sent when they are
// about to say something. These are not: a command or a script the model left running, for no turn
// comes of it when it ends; a question that waits for an answer while the turn is over (Lesson
// 62). They may take all night, and that is when the cache goes.
func (s *Session) quiet() bool {
	return s.active == nil && len(s.besides) == 0 && (s.warm == nil || s.warm.over())
}

// idleIn is how long the loop is to wait before it looks whether to have a summary written (idle);
// false: there is nothing to look at.
func (s *Session) idleIn() (time.Duration, bool) {
	c := s.cfg.Load()
	if w := c.AutoCompact; w.Idle <= 0 || w.Off || c.OneTurn {
		return 0, false
	}
	if s.active != nil || len(s.besides) > 0 {
		return 0, false // the loop hears of it when they are over
	}
	switch now := s.extent(); {
	case now.items == 0, now == s.rest.seen:
		return 0, false
	case !s.quiet():
		return glance, true // it does not hear of a warmup
	}
	return min(max(c.left(s.kept)-c.AutoCompact.Idle, 0), glance), true
}

// tick is what the loop hears once d is over; nil, which it never does, if not ok.
func (r *rest) tick(d time.Duration, ok bool) <-chan time.Time {
	switch {
	case !ok:
		r.stop()
		return nil
	case r.timer == nil:
		r.timer = time.NewTimer(d)
	default:
		r.timer.Reset(d)
	}
	return r.timer.C
}

func (r *rest) stop() {
	if r.timer != nil {
		r.timer.Stop()
	}
}

// idle looks at the conversation, if it is time for that, while nobody is there.
func (s *Session) idle() {
	s.settleWarm()
	if d, ok := s.idleIn(); !ok || d > 0 {
		return // it was a glance
	}
	s.rest.seen = s.extent()
	tc, done := s.asTurn()
	defer done()
	read := tc.last.read()
	d := &draft{n: read.items, idle: true, answered: true}
	l := tc.idle()
	if d.cost = l.Bet.Costs(); l.Not == "" && !tc.onTheSide(tc.cfg.model(), d, l.Size) {
		l.Not = engine.NoWay
	}
	tc.emit(TurnEvent{l})
	if l.Not == "" {
		s.rest.job = d
		tc.emit(TurnEvent{engine.CompactingAhead{Size: l.Size, Idle: true}})
	}
}

// written is what the loop hears once the summary it had begun is there, or none will be; nil,
// which it never does, if none was begun.
func (r *rest) written() <-chan struct{} {
	if r.job == nil {
		return nil
	}
	return r.job.done
}

// aheadReady is for when it is. Somebody may be there again by then, and a turn may run: the
// summary is there for later, all the same.
func (s *Session) aheadReady() {
	d := s.rest.job
	s.rest.job = nil
	if s.ahead.of(d.window) != d {
		return // it was put in already, or somebody has said why it is of no use
	}
	if d.err != nil {
		if s.ahead.dropIf(func(j *draft) bool { return j == d }) != nil {
			s.deliver(Event{Msg: TurnEvent{engine.AheadDropped{Err: d.err, Took: d.took}}})
		}
		return
	}
	// The request for it was the conversation, down to its last item: the server has read that
	// once more, and has it for another half hour.
	kept := promptcache.Kept{Read: d.began}
	if s.active == nil && s.kept.Read.Before(d.began) { // a turn that runs keeps count of it itself
		s.kept.Read = d.began
		kept = s.kept
	}
	s.deliver(Event{Msg: TurnEvent{engine.AheadReady{Took: d.took, Usage: d.used, Left: s.cfg.Load().left(kept)}}})
}

// inTime is a model that is not asked any more once ok says no: d, for which it is asked, is
// stopped instead. A request that fails is sent again, after a while, or once there is a network;
// the lid may be closed meanwhile. By then the server may have dropped what it was to read at the
// low price.
type inTime struct {
	model.Model
	d  *draft
	ok func() bool
}

var errTooLate = errors.New("it was not written before the server may have dropped the conversation from its cache")

func (m inTime) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if !m.ok() {
		m.d.stop()
		return nil, errTooLate
	}
	return m.Model.Stream(ctx, p)
}

// asTurn is the session as a turn sees it, for the loop to look at while none runs. Call done
// before the next one starts.
func (s *Session) asTurn() (tc *turnContext, done func()) {
	p := &permit{}
	tc = s.turnContext("", p)
	tc.pending = newPendingInput()
	tc.req = tc.tools(tc.history.ForPrompt())
	return tc, p.revoke
}

// idle is what there is to say of a summary for when nobody is there.
func (tc *turnContext) idle() (l engine.IdleLook) {
	c := &tc.cfg
	m := c.model()
	last, _ := tc.last.get()
	kept, beside := tc.last.sent()
	read, items := tc.last.read(), tc.history.ForPrompt()
	old := items[:read.items]
	l.Since, l.Left = c.since(kept.Read), c.left(kept)
	l.Size = read.size(old, tc.req, m.UsableContextWindow())
	program, err := c.Access.For(m)
	tc.asks = program
	_, un := tc.unopened(m)
	switch {
	case l.Left == 0:
		l.Not = engine.TooLate
	case c.cold(last.by, kept, beside, tc.req):
		l.Not = engine.Elsewhere
	case !read.keeps:
		l.Not = engine.NotKept
	case err != nil, un:
		l.Not = engine.NoWay
	case !compact.Worth(old):
		l.Not = engine.TooLittle
	}
	if l.Not != "" {
		return l
	}
	d := tc.ahead.of(tc.window)
	if d != nil && d.over() && d.err != nil { // it was begun near the line, and no turn has seen it since
		tc.noAhead(d, d.err)
		d = nil
	}
	l.Bet = tc.bet(m, read, d, l.Size.Total())
	switch k := c.Limits; {
	case !l.Bet.Worth() && d != nil:
		l.Not = engine.There
	case !l.Bet.Worth(), l.Size.Total() < c.AutoCompact.IdleFrom:
		l.Not = engine.TooLittle
	case k != nil && !k.RoomUnasked(m.Slug, l.Size.Total(), time.Now()):
		l.Not = engine.LowQuota
	}
	return l
}

// bet is what it is to have a summary written now of what the server has read. d is the one there
// is; nil: there is none.
func (tc *turnContext) bet(m models.Info, read lastRead, d *draft, size int64) compact.Bet {
	b := compact.Bet{Kept: read.cached, New: max(size-read.cached, 0) + tokencount.Items(tc.history.ForPrompt()[read.items:]) + asking, Rates: promptcache.RatesOf(m.Slug, tc.cfg.Engine.CacheTTL)}
	b.Without, b.With = tc.forNothing(m), tc.withSummary(m, read.items, true)
	if d != nil {
		b.Without = min(b.Without, tc.withSummary(m, d.n, d.idle))
	}
	return b
}

// forNothing is about how many tokens the next request has if the server has nothing of the
// conversation any more: what is old in it is made shorter then (Lesson 101).
func (tc *turnContext) forNothing(m models.Info) int64 {
	n := tc.size(m, nil).Total()
	if o, ok := tc.older(tc.whole.ForPrompt()); ok {
		last, tools := tc.last.get()
		n -= o.asCounted(o.look().Spares, last, tools)
	}
	return n
}

// asking is about how many tokens it takes to ask for a summary.
const asking = 300

// withSummary is about how many it has if a summary takes the place of the first n items. What
// came after them stays, and if idle, what the user was told.
func (tc *turnContext) withSummary(m models.Info, n int, idle bool) int64 {
	items := tc.history.ForPrompt()
	size := tc.least(m, items[:n], false).size.Total() + tokencount.Items(items[n:])
	if compact.Summarized(items[:n]) < 0 {
		size += compact.Words // least has it as long as the last one
	}
	if idle {
		size += tokencount.Text(compact.Told(items[:n]))
	}
	return size
}

// coldAhead says whether the summary there is, for whatever reason it was written, is to be put
// in now, before the turn's next request, because the server may have dropped the conversation
// from its cache: that is read as new in any case, and is to be short. Not if it is hardly
// shorter than what can be had for nothing: with that the model can look up again what is gone
// (Lesson 101), so it has to save at least what it has cost.
//
// One that is still being written is not waited for. Then somebody came back while the server
// was reading the conversation, and has it read once more for little; or the lid was closed in
// the middle of it.
func (tc *turnContext) coldAhead(m models.Info) bool {
	d := tc.ahead.of(tc.window)
	if d == nil || !d.over() || d.err != nil {
		return false
	}
	last, _ := tc.last.get()
	kept, beside := tc.last.sent()
	if !tc.cfg.cold(last.by, kept, beside, tc.tools(tc.history.ForPrompt())) || len(tc.history.ForPrompt()) < d.n {
		return false
	}
	saves := tc.forNothing(m) - tc.withSummary(m, d.n, d.idle)
	return saves > 0 && promptcache.RatesOf(m.Slug, tc.cfg.Engine.CacheTTL).Write*float64(saves) >= d.cost
}

// coldAhead is the turn's, for when none runs.
func (s *Session) coldAhead(m models.Info) bool {
	if s.ahead.of(s.window) == nil {
		return false
	}
	tc, done := s.asTurn()
	defer done()
	return tc.coldAhead(m)
}

// longAgo says that the summary there is was written while nobody was there, and that they have
// said and done so much since that it is not what somebody wants who asks for one: more than a
// fifth of the conversation would stay as it is.
func (tc *turnContext) longAgo(m models.Info) bool {
	d := tc.ahead.of(tc.window)
	if d == nil || !d.idle {
		return false
	}
	items := tc.history.ForPrompt()
	return len(items) >= d.n && 5*tokencount.Items(items[d.n:]) > tc.size(m, nil).Total()
}
