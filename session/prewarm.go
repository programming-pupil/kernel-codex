package session

import (
	"context"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
)

// Lesson 33: while the user is still typing, the session gets the model
// ready for the turn to come (engine.Prewarm): the next turn's request,
// but for the user's words. The warmup runs on its own; the next regular
// turn takes it over, and waits for it to end before its first request,
// so that request goes over the connection the warmup made ready. Codex
// schedules its warmup as a session starts, and a host may schedule one
// for an idle thread (schedule_startup_prewarm in
// core/src/session/startup_prewarm.rs, CodexThread::prewarm).

// Prewarm gets the model ready for the next turn, if the session is idle
// and its model can (model.Prewarmer). Submit it as a session starts, and
// whenever the session has been idle a while, before the user is likely
// to say something: a connection the server has closed since is opened
// again, and the history sent ahead. A turn running, a warmup on its way:
// it does nothing. It reports nothing either: a warmup that fails changes
// nothing, the next turn does what it would have done without. What it cost,
// it does report (Spent): it is a request as any other.
type Prewarm struct{}

func (Prewarm) isOp() {}

// DefaultPrewarmWait is how long a turn waits for a warmup on its way,
// counted from the warmup's start, when Config.PrewarmWait is 0: Codex
// waits for its provider's websocket_connect_timeout_ms, 15 seconds by
// default.
const DefaultPrewarmWait = codexapi.DefaultConnectTimeout

// warmup is one warmup on its way, or done, until a regular turn takes it
// over. Only the loop touches the field that holds it.
type warmup struct {
	started time.Time
	cancel  context.CancelFunc
	done    chan struct{} // closed once the warmup has ended
	failed  bool          // it did; to be read after done
}

// over says that w has ended.
func (w *warmup) over() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// read says that the server has read what w sent it, as far as anybody knows: one that failed, or
// was given up on, may have come to nothing. Lesson 105.
func (w *warmup) read() bool { return w.over() && !w.failed }

// kept is k once the server has read what w sent it.
func (w *warmup) kept(k promptcache.Kept) promptcache.Kept {
	switch {
	case k.Read.IsZero(): // it is the first it hears of it
		return k.Asked(w.started, 0)
	case k.Read.Before(w.started):
		k.Read = w.started
	}
	return k
}

// prewarm starts a warmup, if the session is idle and none is on its way.
// It builds the warmup as the next turn would build its first request,
// from the config in force and the history as it is now.
func (s *Session) prewarm(ctx context.Context) {
	if s.active != nil {
		return // the turn's own requests keep the connection warm
	}
	if w := s.warm; w != nil && !w.over() {
		return // on its way: the next turn takes it
	}
	s.settleWarm() // over: whatever it got ready, the model keeps
	s.warm = nil
	cfg := s.cfg.Load()
	if _, ok := cfg.Engine.Model.(model.Prewarmer); !ok {
		return
	}
	if len(cfg.Access.Required) > 0 {
		// A warmup asks for no access program: what the host requires
		// would refuse it. Codex sends it, and has it refused (Lesson 37).
		return
	}
	m := cfg.model()
	ecfg := cfg.forRequests(m)
	// A warmup asks for no access program, as Codex's: the turn that
	// takes it over asks for its own (Lesson 37).
	ecfg.AccessProgram = ""
	if s.coldAhead(m) {
		return // there is a summary, and the next turn goes on from that (Lesson 105)
	}
	// Lesson 101: what is old goes now if it is to go, and not when the turn starts, for
	// nothing would go on from the warmup then.
	s.shortenIdle(cfg, m)
	// The loop's to read now: no turn runs. As the turn after it will send
	// it, pictures left out if the model takes none (Lesson 60).
	items := s.history.ForPrompt()
	ecfg.Declared = cfg.declares(items, ecfg.ResponsesLite) // Lesson 85
	req := &requestTools{now: ecfg.Tools, later: cfg.DeferredFor(m), declared: ecfg.Declared, whole: !cfg.IncrementalExecTools}
	// Of all the turn will say before the user's words, the warmup says what
	// comes first, the tools (catchUp): so the turn's request goes on from it.
	items = append(items, req.changed(items)...)
	sent := s.last.size(s.lastTools, items, req, 0).Total()
	if by := s.last.by.model; by != "" && by != m.Slug && s.tooMuchFor(cfg, m, sent) {
		return // it is made short first (Lesson 98): nothing would go on from the warmup
	}
	if sealedIn(items) && (cfg.opens(m, s.madeBy()) == cannotOpen || s.unread.sealedFor(m.Slug) != nil) {
		return // so it is here, and the server would not take the warmup either (Lesson 103)
	}
	ecfg.Billed = func(b engine.Bill) { s.billedWarmup(b, sent) } // Lesson 89
	h := cfg.thoughts(cfg.pictures(snapshot(items), m), &s.unread)
	if cfg.Lookup != nil {
		if r := ecfg.Reasoning; r != nil {
			r.Effort = s.pin.forWarmup(m, r.Effort) // forRequests made it: the warmup's own
		}
		h = updatesView{History: h, reads: m.SupportsReasoningEffortUpdates}
	}
	h = forTools{History: h, req: req} // Lessons 63 and 65
	ecfg.Meta = &model.Metadata{InstallationID: cfg.InstallationID, SessionID: s.id, ThreadID: s.id,
		WindowID: model.Window(s.id, s.window), Kind: model.KindPrewarm, Extra: cfg.Metadata}
	wctx, cancel := context.WithCancel(ctx)
	w := &warmup{started: time.Now(), cancel: cancel, done: make(chan struct{})}
	s.warm = w
	go func() {
		defer close(w.done)
		defer cancel()
		w.failed = engine.Prewarm(wctx, ecfg, h) != nil // then the turn goes on without
	}()
}

// settleWarm notes what the server has read of the conversation by the warmup, once that is
// over: all of it again, if it did not fail (Lesson 105). Nobody else is at the session then.
func (s *Session) settleWarm() {
	if w := s.warm; w != nil && w.read() {
		s.kept = w.kept(s.kept)
	}
}

// tooMuchFor says whether size is over m's line, or, with nobody to make the conversation
// short, over its window: the next turn sends m no request with all of it. Lesson 98.
func (s *Session) tooMuchFor(cfg *Config, m models.Info, size int64) bool {
	if cfg.AutoCompact.Off {
		limit := m.UsableContextWindow()
		return limit > 0 && size >= limit
	}
	_, at := cfg.AutoCompact.Line(m).Passed(size, s.last.first)
	return at > 0
}

// wait waits for w to end, for no longer than d from its start: past that,
// it stops the warmup, and the turn goes on without it. If ctx ends first,
// the turn was stopped while it waited: wait stops the warmup and returns
// ctx's error. Codex's SessionStartupPrewarmHandle::resolve.
func (w *warmup) wait(ctx context.Context, d time.Duration) error {
	select {
	case <-w.done:
		return nil
	default:
	}
	t := time.NewTimer(time.Until(w.started.Add(d)))
	defer t.Stop()
	select {
	case <-w.done:
		return nil
	case <-t.C:
		w.cancel()
		return nil
	case <-ctx.Done():
		w.cancel()
		return ctx.Err()
	}
}

// stop stops w and waits for it to end: once it returns, the warmup has
// left the model alone. Codex's abort on shutdown awaits the task too.
func (w *warmup) stop() {
	w.cancel()
	<-w.done
}

// prewarmWait is c.PrewarmWait, or its default.
func (c *Config) prewarmWait() time.Duration {
	if c.PrewarmWait > 0 {
		return c.PrewarmWait
	}
	return DefaultPrewarmWait
}

// forWarmup is the effort a warmup sends at the top level, for model m:
// the effort pinned for m, or, if none is, effort, which it pins. The
// warmup is the conversation's first request on m: the turn after it
// sends what it sent, and a change made meanwhile goes as a
// configuration_update item, so that it can carry on from the warmup.
// Codex's warmup sets the baseline the same way (reasoning_effort_for_request
// in startup_prewarm.rs). A warmup records nothing in the history.
func (p *effortPin) forWarmup(m models.Info, effort string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !m.SupportsReasoningEffortUpdates || !slices.Contains(knownEfforts, effort) {
		return effort
	}
	if p.model != m.Slug {
		p.model, p.effort = m.Slug, effort
	}
	return p.effort
}

// snapshot is the history as it was when the warmup was built: only read.
type snapshot []codexapi.Item

func (h snapshot) Record(...codexapi.Item)    { panic("session: a warmup records nothing") }
func (h snapshot) ForPrompt() []codexapi.Item { return slices.Clone([]codexapi.Item(h)) }
