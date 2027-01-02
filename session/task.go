package session

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/plan"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/turndiff"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 10: a turn is a task. The session knows no kind of work by name:
// it starts every task the same way, one at a time, and closes the books
// on every task the same way.

// task is one kind of work that takes a turn: answering user input, and
// in later lessons compacting the history, reviewing a change. The
// session holds one turn at a time; the task in it is the only one that
// writes the history. Codex's SessionTask is the same (core/src/tasks/
// mod.rs): kind, span_name, run, and abort, the clean-up after a task is
// stopped, which no task here needs yet.
type task interface {
	kind() taskKind
	// run does the work and says how it went. It must return soon once
	// ctx ends: that is how the session stops it. It reports through
	// tc.emit; TurnStarted and TurnComplete are the session's to send.
	// input is the words of what the user said; tc.said is all of it.
	run(ctx context.Context, tc *turnContext, input string) (engine.Result, error)
}

// taskKind names a kind of task. Codex's TaskKind has three: Regular,
// Review, Compact.
type taskKind string

const kindRegular taskKind = "regular"

// turnContext is what a task works with: the turn's id, the session's
// config, the history, and a way to report. Codex's TurnContext carries
// much more: the model, the sandbox, the working directory, ...
type turnContext struct {
	id string // the turn's id: the submission that started it
	// said is what the user said to start it, which its task records; if it
	// is empty, nothing: it goes on for input steered in, say (Lesson 60).
	said      utterance
	sessionID string // the session's (Lesson 30)
	cfg       Config
	history   engine.History // the session's, through the turn's permit
	// whole is history with the pictures in it that the turn's model does not take:
	// another may (as). Lesson 98.
	whole engine.History
	// fitted is how much of what each call returned there is room for. Lesson 106.
	fitted *fitting
	// left is how much more went into the conversation as the last request did. Lesson 106.
	left     *atomic.Pointer[compact.Remaining]
	windows  *newWindows   // Lesson 107
	emit     func(Msg)     // puts an event with the turn's id on the queue, through the permit
	pending  *pendingInput // the input steered into the turn (Lesson 12)
	pin      *effortPin    // the session's: the effort its requests send (Lesson 24)
	warm     *warmup       // the warmup a regular turn waits for, if any (Lesson 33)
	checks   *sideChecks   // the session's: catalog checks on the side (Lesson 34)
	last     turnLast      // the session's: who answered last, and the usage (Lesson 35)
	absent   *absent       // the session's: the models it cannot ask any more (Lesson 98)
	unsealed *absent       // the session's: the models its server makes nothing short with (Lesson 102)
	unread   *unread       // the session's: what the server could not open (Lesson 103)
	inWords  *atomic.Bool  // the session's: the server is not asked any more (Lesson 103)
	// window is the session's: only a turn changes it, and none beside it. Lesson
	// 95.
	window int64
	// replace puts a short conversation in the place of the session's, all at
	// once (Session.replace), through the permit; false if it was too late for
	// that. Lesson 95.
	replace func(compact.Short, engine.Compacted, rollout.Item) bool
	// dropped is the session's, too. Lesson 95.
	dropped int
	// older is Session.older, with the turn's settings, and replaceOld puts results made
	// short in the place of the long ones, as replace does with all of it. Lesson 101.
	older      func([]codexapi.Item) (older, bool)
	replaceOld func([]codexapi.Item, int64, engine.Shortened) bool
	// original is what was said before the server made something of it. Lesson 103.
	original func() (original, error)
	// past is all that is kept of the session. Lesson 109.
	past func() (*rollout.Saved, error)
	// persist writes lines to the session's file, if it has one, through
	// the permit: a turn left behind writes nothing more (Lesson 38).
	persist func(...rollout.Item)
	// book puts a request in the session's account, and not through the
	// permit: what a turn left behind has sent is paid for too. Lesson 89.
	book func(spend.Entry)
	// program, if not nil, is the access program the turn asks for, by
	// name, "" for none: the one it started with, as it goes on (Lesson
	// 40). nil: Config.Access works it out.
	program *string
	// asks is the one its requests ask for, worked out by its task. Lesson 96.
	asks string
	// terminals are the session's commands, for the turn's calls to run
	// and poll (Lesson 50).
	terminals *unifiedexec.Manager
	// rules reads the rules that hold where the session works; nil: nobody
	// asked for them. Lesson 81.
	rules *agentsmd.Reader
	// cells are the session's scripts, and floor is where its calls run.
	// Lesson 72.
	cells *tools.Cells
	floor *engine.Floor
	// startedHere are the session's own notes of what it has going. Lesson 99.
	startedHere *startedNotes
	// saving is how the outputs the model gets a part of are saved. Lesson 92.
	saving saving
	// shell is how the turn's commands start, the model's and the user's.
	// Lesson 54.
	shell usershell.Commands
	// diff is what the turn has changed, from its first request to its
	// last: also those it goes on with for input steered in. Lesson 57.
	diff *turndiff.Tracker
	// images is how big a picture the turn's model takes from a tool; or,
	// if it takes none, noImages is why. Lesson 59.
	images   images.Budget
	noImages string
	// waits are what the turn waits for the client to answer; the loop has
	// them in the slot. Lesson 61.
	waits *waits
	// approvals is the session's. Lesson 110.
	approvals *consents
	// once are the session's: what the user has been told of its sandbox. Lesson 120.
	once *toldOnce
	// hadRead is what the model had read when it made the calls. Lesson 114.
	hadRead *hadRead
	// inForce is the session's config in force, where new tools of the
	// host's are found; host is what a call to one of them has to pass;
	// given are the tools the request the turn is at was made with, from
	// the config: its calls are to those. Lesson 67.
	inForce func() *Config
	host    *hostGate
	given   []codexapi.Tool
	// prompt are the instructions the turn's model goes by, once they were
	// asked for (Config.InstructionsNow). Lesson 84.
	prompt *string
	// req are the tools of the request the turn is at; nil: it has come to
	// none (tools).
	req *requestTools
	// answered says that the turn's work is done, with what result, and that what it
	// does now is for the next; nil: it is at work (again). Lesson 96.
	answered func(*engine.Result)
	// short is how the turn fared with making the conversation short. Lesson 96.
	short shortenings
	// ahead is the session's summary that is written on the side, if there is one. Lesson 104.
	ahead *ahead
}

// regularTask answers user input: one turn of the engine, whose events go
// out as TurnEvents. The engine takes what is steered into the turn
// before each request. Codex's RegularTask runs run_turn, and runs it
// again while input steered into the turn waits (Lesson 12).
type regularTask struct{}

func (regularTask) kind() taskKind { return kindRegular }

func (regularTask) run(ctx context.Context, tc *turnContext, _ string) (engine.Result, error) {
	// The access program of the turn's model, first: a turn that cannot
	// ask as it should sends nothing, and keeps nothing of its input, so
	// the next, with that put right, starts clean. Codex's exec works out
	// the saved choice before it starts the turn, the same way; the other
	// checks Codex makes as each request goes, the input recorded by then:
	// kcodex makes them all here, once, as each request of the turn asks
	// for the same (Lesson 37).
	m := tc.cfg.model()
	access := tc.cfg.Access
	if p := tc.program; p != nil { // a turn going on asks for what it asked (Lesson 40)
		access.Program, access.Auto = *p, false
	}
	program, err := access.For(m)
	if err != nil {
		if w := tc.warm; w != nil {
			w.cancel() // the turn took it over, and sends nothing
		}
		return engine.Result{}, err
	}
	tc.asks = program
	// The settings the turn runs with go to the file before anything the
	// turn records: Codex writes a turn_context line too (Lesson 38).
	tc.persist(tc.contextLine(program))
	if w := tc.warm; w != nil {
		// The first request goes over what the warmup gets ready: wait for
		// it, as long as Config.PrewarmWait allows. Stopped meanwhile, the
		// turn sends nothing; the user's input goes into the history all
		// the same, as Codex records it (Lesson 33).
		tc.warm = nil
		if err := w.wait(ctx, tc.cfg.prewarmWait()); err != nil {
			tc.recordInput()
			return engine.Result{}, err
		}
		tc.last.warmed(w) // Lesson 105
	}
	var warned string
	warn := func(err error) {
		// Its catalog entry asks for what cannot be. Codex fails the turn;
		// the tools work as well without the words (Lesson 58).
		if err != nil && err.Error() != warned {
			warned = err.Error()
			tc.emit(TurnEvent{engine.Warning{Message: fmt.Sprintf("model catalog: %s: %v: none is used", tc.cfg.Engine.ModelName, err)}})
		}
	}
	cfg, b := tc.setUp(m, warn)
	tc.moved(cfg.Tools) // Lesson 108
	// The user's message starts what the turn records; a change of effort
	// (configuration_update) goes after it.
	now, said := tc.opening(tc.history.ForPrompt(), tc.tooLong)
	how := shortening{phase: engine.BeforeTurn}
	if len(now)+len(said) == 0 { // a turn goes on: for input that came in, or in another process
		how.phase = engine.WithinTurn
	}
	window := tc.window
	if err := tc.begin(ctx, m, now, said, &how); err != nil {
		return engine.Result{Requests: how.sent}, err
	}
	if tc.window != window {
		cfg, b = tc.setUp(m, warn)
	}
	var from *engine.Paused
	for {
		window, before := tc.window, how.sent
		if err := tc.makeRoom(ctx, &how); err != nil {
			return engine.Result{Requests: how.sent}, err
		}
		if tc.window != window { // the conversation is another, and what goes with it
			cfg, b = tc.setUp(m, warn)
		}
		if how.sent > before || from == nil && how.sent > 0 {
			if from == nil {
				from = &engine.Paused{}
			}
			from.Requests = how.sent
		}
		cfg.From = from
		began, replies := len(tc.history.ForPrompt()), tc.short.replies
		res, err := tc.leg(ctx, m, cfg, b, warn)
		if res.Paused == nil {
			return res, err
		}
		from = res.Paused
		next := shortening{phase: engine.WithinTurn, sent: res.Requests}
		if err != nil { // the request was too long for the server (Lesson 97), or it cannot read it
			if _, shut := model.AsUnreadable(err); shut { // Lesson 103
				if tc.notOpened(m.Slug, tc.cfg.thoughts(tc.history, tc.unread).ForPrompt(), err) == nothingUnread {
					return engine.Result{Requests: res.Requests}, err
				}
			} else if err := tc.refused(err); err != nil {
				return engine.Result{Requests: res.Requests}, err
			}
			now := len(tc.history.ForPrompt())
			if ctx.Err() != nil { // left behind, maybe, and nothing was read (turnHistory.ForPrompt)
				return engine.Result{Requests: res.Requests}, context.Cause(ctx)
			}
			if tc.short.replies == replies && how.fresh > 0 { // what the user said is not answered yet
				next.phase, next.fresh, next.since = how.phase, how.fresh, how.since+now-began
			}
		}
		how = next
	}
}

// setUp is what the turn's requests are made with, to model m, as the conversation
// is now. The turn's model decides (Lesson 24).
func (tc *turnContext) setUp(m models.Info, warn func(error)) (engine.Config, besides) {
	cfg, b, err := tc.cfg.requests(m)
	warn(err)
	cfg.AccessProgram = tc.asks
	cfg.Declared = tc.cfg.declares(tc.history.ForPrompt(), cfg.ResponsesLite) // Lesson 85
	tc.req = &requestTools{now: cfg.Tools, later: b.later, declared: cfg.Declared, whole: !tc.cfg.IncrementalExecTools}
	return cfg, b
}

// leg runs the turn from where it is: to its end, or until the conversation is too
// long for the next request (engine.Result.Paused, Lesson 96). cfg and b are setUp's.
func (tc *turnContext) leg(ctx context.Context, m models.Info, cfg engine.Config, b besides, warn func(error)) (engine.Result, error) {
	h := tc.cfg.thoughts(tc.history, tc.unread) // Lesson 103
	if tc.cfg.Lookup != nil {
		var effort string
		if cfg.Reasoning != nil {
			effort = cfg.Reasoning.Effort
		}
		if pinned := tc.pin.forTurn(tc, m, effort); cfg.Reasoning != nil {
			cfg.Reasoning.Effort = pinned // forRequests made this Reasoning: the turn's own
		}
		h = updatesView{History: h, reads: m.SupportsReasoningEffortUpdates}
	}
	h = forTools{History: h, req: tc.req} // Lessons 63 and 65
	cfg.Retool = tc.retool(tc.req, warn)  // Lesson 67
	cfg.Meta = tc.metadata()
	search := tc.newSearch(m, cfg.Meta) // Lesson 64
	drawing := tc.newDrawing(cfg.Meta)  // Lesson 69
	by := tc.answerer(m)
	var sent tokencount.Size
	var read int                                                        // how many items the request has. Lesson 104
	var at time.Time                                                    // when it was sent. Lesson 105
	cfg.Billed = func(b engine.Bill) { tc.billed(spend.Turn, b, sent) } // Lesson 89
	cfg.Notify = func(ev engine.Event) {
		switch e := ev.(type) {
		case engine.RequestSent:
			sent, read, at = tc.size(m, nil), len(tc.history.ForPrompt()), time.Now()
			e.Context = sent              // Lesson 88
			e.Remaining = tc.remaining(m) // Lesson 106
			tc.left.Store(&e.Remaining)
			tc.windows.blank.Store(nothingIn(tc.history.ForPrompt())) // Lesson 107
			tc.fit(m, e.Remaining)
			tc.hadRead.sent(e.Input) // Lesson 114
			if search != nil {
				search.asked(e.Input)
			}
			if drawing != nil {
				drawing.asked(e.Input)
			}
			ev = e
		case engine.ToolStarted:
			if e.Parent == "" { // Lesson 106: in their order, before any of them runs
				tc.fitted.started(e.Call.CallID)
			}
		case engine.ToolDone:
			tc.hadRead.done(e)
		case engine.ReplyReceived:
			// Who answers, and the usage: what the next turn checks the history
			// against (Lesson 35).
			tc.last.replied(by, e.Reply.Usage, tc.req, read, at)
			tc.absent.back(by.model)
			tc.pin.replied()
			tc.short.replies++ // Lesson 96
			tc.proven()        // Lesson 98
		}
		tc.emit(TurnEvent{ev})
	}
	if m := tc.cfg.Models; m != nil {
		cfg.ModelsETag = sawModelsETag(m, tc.checks) // Lesson 34
	}
	cfg.Remind = tc.remind(m) // Lesson 68
	cfg.Floor = tc.floor      // Lesson 72
	// Lesson 115: -yolo is for what no rule is about.
	if tc.cfg.Approvals != ApprovalsOff || tc.cfg.Rules.Has(execpolicy.Prompt, execpolicy.Forbidden) || tc.cfg.Permissions != nil {
		cfg.Approve = tc.approve // Lesson 110
	}
	cfg.Pending = tc.came
	cfg.Pause = func() bool { // Lesson 96
		if _, _, _, asks := asksAnew(tc.history.ForPrompt()); asks { // Lesson 107
			return true
		}
		l := tc.look(m, 0)
		if _, _, _, due := tc.old(l); due || l.at > 0 { // Lesson 101
			return true
		}
		tc.writeAhead(m, l, false)                 // Lesson 104
		return tc.readyAhead(l) || tc.coldAhead(m) // Lesson 105
	}
	if tc.cfg.InstantInterrupt {
		cfg.Preempt = tc.pending.arrived // Lesson 14
	}
	// What the turn's calls get to know of it: where it runs, the
	// session's commands, how much of a tool's output its model keeps
	// (Lesson 50), which environment its commands get (Lesson 53), in which
	// shell (Lesson 54), which of them nobody is asked about (Lesson 111), or nobody may run (Lesson 115), where it adds up its changes (Lesson 57), who is
	// told of its plan (Lesson 58), what pictures its model takes (Lesson
	// 59), how to ask the user (Lessons 61 and 62), how to search the web
	// (Lesson 64), which tools there are to look for (Lesson 65), how to
	// call the host's (Lesson 66), which of those there were (Lesson 67),
	// what time it is, and when something comes in (Lesson 68), who draws,
	// and which pictures there are (Lesson 69), what a script may call, and
	// how (Lesson 70), which scripts run on (Lesson 72), and where the outputs
	// go that are too long for the model (Lesson 92).
	turn := tools.Turn{Cwd: tc.cfg.Cwd, Terminals: tc.terminals, Truncation: m.TruncationPolicy,
		NoTTY: tc.cfg.NoTTY, Env: tc.cfg.CommandEnv, ThreadID: tc.sessionID, Shell: tc.shell, Looks: tc.cfg.ReadOnly, Rules: tc.cfg.Rules, Diff: tc.diff,
		Plan:   func(u plan.Update) { tc.emit(TurnEvent{engine.PlanUpdate{Update: u}}) },
		Images: tc.images, NoImages: tc.noImages, Ask: tc.ask, Deferred: b.later, Dynamic: tc.callHost, Gone: tc.gone,
		Scriptable: b.scripts, Nested: engine.Nested, Cells: tc.cells, Outlive: engine.Outlive,
		Clock: tc.cfg.Clock, Came: tc.pending.came, Held: tc.approvals.heldUp,
		Outputs: tc.saving.folder, Reader: tc.saving.how, Wash: tc.cfg.WashOutputs, Screens: tc.cfg.Screens,
		Post: func(callID string, qs []ask.Posted) {
			tc.emit(TurnEvent{engine.QuestionsPosted{CallID: callID, Questions: qs}})
		}}
	if tc.cfg.FitOutputs { // Lesson 106
		turn.Fits = tc.fitted.of
	}
	if a := tc.cfg.AgentsMD; a != nil && a.Home != "" { // Lesson 116
		if home, err := filepath.EvalSymlinks(a.Home); err == nil { // the paths of a patch are real
			turn.Home = home
		}
	}
	var err error
	if turn.Door, err = tc.cfg.door(tc.sessionID, tc.saving.folder); err != nil { // Lesson 118
		return engine.Result{}, err // not one without a door
	}
	turn.Permissions = tc.cfg.Permissions.InForce()                           // Lesson 119
	turn.Cages, turn.Unasked = tc.cfg.Cages, tc.cfg.Approvals == ApprovalsOff // Lesson 120
	turn.Tell = func(s string) {
		if tc.once.first(s) {
			tc.emit(TurnEvent{engine.Warning{Message: s}})
		}
	}
	if k := tc.cfg.Remember; k != nil {
		turn.Kept, turn.Keeps = k.Rules, tc.cfg.keeps()
	}
	turn.Remaining = func() (int64, bool) { // Lesson 106
		if r := tc.left.Load(); r != nil {
			return r.Tokens, r.Known
		}
		return 0, false
	}
	turn.NewWindow = tc.mayStartAnew // Lesson 107
	if search != nil {
		turn.Search, turn.MadeUp = search.search, tc.madeUp // Lesson 114
	}
	turn.Pictures = tc.cfg.ImageGen.SessionDir(tc.sessionID)
	if drawing != nil {
		turn.Draw, turn.Shown = drawing.draw, drawing.pictures
	}
	ctx = tools.WithTurn(ctx, turn)
	return engine.RunTurn(ctx, cfg, h, "") // the message is recorded: it may be more than a string
}

// opening is what starts the turn, if the user said anything: now, what the
// model has to be told of how things are (Lesson 83), then said, what the
// program brought with the user's words (Lesson 82), and those.
//
// items is the conversation it comes after; tooLong hears what of it was cut.
func (tc *turnContext) opening(items []codexapi.Item, tooLong func(string)) (now, said []codexapi.Item) {
	if tc.said.isEmpty() {
		return nil, nil
	}
	now = tc.catchUp(items)
	return now, tc.said.after(slices.Concat(items, now), tc.cfg.UntrustedAsMessages, tooLong)
}

// recordInput records the turn's opening, in one go: a turn stopped has all of
// it in the history or none.
func (tc *turnContext) recordInput() {
	now, said := tc.opening(tc.history.ForPrompt(), tc.tooLong)
	tc.history.Record(slices.Concat(now, said)...)
}

// told are us, which came in while the turn ran, as the history gets them now.
// Lesson 82.
func (tc *turnContext) told(us []utterance) []codexapi.Item {
	return allAfter(us, tc.history.ForPrompt(), tc.cfg.UntrustedAsMessages, tc.tooLong)
}

// tooLong tells the client that what it brought under key was cut.
func (tc *turnContext) tooLong(key string) {
	tc.emit(TurnEvent{engine.Warning{Message: fmt.Sprintf("the context %q is over %d tokens: the model is told its start and its end", key, hostcontext.Limit)}})
}

// metadata is what each request of the turn says of who asks: this
// installation, this session, this turn. A session of kcodex is one
// conversation: its id is the thread's too, as a root thread's is in
// Codex ("session_id is equal to the root thread's ID",
// core/src/session/session.rs). Lesson 30.
func (tc *turnContext) metadata() *model.Metadata {
	return &model.Metadata{
		InstallationID: tc.cfg.InstallationID,
		SessionID:      tc.sessionID,
		ThreadID:       tc.sessionID,
		TurnID:         tc.id,
		WindowID:       model.Window(tc.sessionID, tc.window), // Lesson 95
		Extra:          tc.cfg.Metadata,
	}
}
