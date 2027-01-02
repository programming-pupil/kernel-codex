package kcodex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 66: tools the program that embeds kcodex describes as a session
// starts, for that session, and runs itself (Config.RunDynamicTool).

// StartOptions are what one session starts with that the others of its
// Agent do not have.
type StartOptions struct {
	// DynamicTools are tools of the program's own, for the model to call
	// besides Config.Tools: plain data, which may come from anywhere. They
	// come after Config.Tools in the requests. The tools are the first
	// thing a request says, and the server's cache keeps no part of them:
	// sessions with different ones share nothing of it (Lesson 77).
	// Session.ReplaceDynamicTools puts others in their place, later.
	DynamicTools []DynamicTool
	// From, if not nil, is what another session wrote down for this one (Session.Handoff).
	// The model is told of it before the user's first words, which should be From.Job: the
	// program runs that. What became of the files it speaks of is looked up now. Lesson 109.
	From *Brief
}

// DynamicToolCall is a call of the model's to one of DynamicTools. Its
// arguments fit the tool's schema.
type DynamicToolCall struct {
	SessionID, TurnID string
	// CallID is the call's own, and the history has it too: a program that
	// writes it down with what it did can tell, later, what became of a
	// call that never got its result. Of a call that a script made it has
	// only the script's call: that ID, "-", and a number (Lesson 70).
	CallID string
	dynamic.Call
}

// StartWith is Start for a session with something of its own. Anything
// wrong with o is an error, all of it at once, a line for each tool, and
// no session starts: the program is there to put it right, and the model
// would only find a tool missing, or not even that. Lesson 66.
func (a *Agent) StartWith(ctx context.Context, o StartOptions) (*Session, error) {
	cfg := a.cfg
	ts, err := a.hostTools(o.DynamicTools)
	if err != nil {
		return nil, fmt.Errorf("kcodex: StartWith:%w", err)
	}
	dir := cfg.Cwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if cfg.HandedOff, err = opening(o.From, dir, cfg.Lookup(cfg.Engine.ModelName).UsableContextWindow()); err != nil {
		return nil, fmt.Errorf("kcodex: StartWith: %w", err)
	}
	cfg.HostTools = ts.Host
	cfg.Engine.SetToolset(ts.All)
	told := a.instruct(&cfg)
	cfg.Rollout = a.thread(&cfg, told, ts.Host)
	s := a.start(ctx, cfg, told)
	a.add(s)
	return s, nil
}

// ReplaceDynamicTools gives the session ts in place of its DynamicTools,
// all of them: a tool that is to stay is in ts as well, and no ts at all
// takes them all away. Config.Tools stay. Anything wrong with ts is an
// error, as it is for StartWith, and so is a session file that cannot be
// written: then nothing has changed.
//
// It is done when it returns. The next request has them, which is the
// turn's running, if there is one: neither is a turn started, nor stopped.
// A call the model makes to a tool it saw, and which ts takes away or
// describes otherwise, does not get to the program: the model reads that
// it was not run. But a call that is with the program by now, or on its
// way to it, is the program's to finish: Config.RunDynamicTool may still be
// called for one, just after. So it is fine to call this from
// RunDynamicTool, and the result then goes to the model as ever.
//
// The session keeps them: resumed or forked, and rolled back, it has what
// it was given last. It says nothing to the model, but for the names of other
// sources to look in (below): a program that wants it to know tells it, with
// the user's next message, or Steer.
//
// It costs: the tools are at the head of every request, and nothing after
// them comes from the server's cache the first time. Tools left for the
// model to look for (Config.ToolSearchFrom) are not at the head: one more, or
// one less, costs nothing, or, if the model had found it, what comes after
// that. Where they come from is told in the conversation: another source is one
// message more (Lesson 84). Only the first of them all, and the last to go,
// bring tool_search itself, and take it away: that is the head again.
//
// Codex has CodexThread::replace_dynamic_tools, which does not check them,
// and refuses for a thread that is written to a file, unless
// allow_persistent_dynamic_tool_updates is on: a Codex older than the line
// it writes would resume the thread with the tools it started with. So
// does a kcodex older than this one. Lesson 67.
func (s *Session) ReplaceDynamicTools(ctx context.Context, ts []DynamicTool) error {
	now, err := s.a.hostTools(ts)
	if err != nil {
		return fmt.Errorf("kcodex: ReplaceDynamicTools:%w", err)
	}
	if err := s.s.ReplaceHostTools(ctx, now); err != nil {
		return fmt.Errorf("kcodex: ReplaceDynamicTools: %w", err)
	}
	return nil
}

// hostTools is ts, copied, and the Agent's tools with them; or what is
// wrong with ts, a line each.
func (a *Agent) hostTools(ts []DynamicTool) (session.HostTools, error) {
	ts = dynamic.Clone(ts)
	if len(ts) > 0 && a.runDynamic == nil {
		return session.HostTools{}, errors.New(" DynamicTools, and no Config.RunDynamicTool to run them")
	}
	reg, err := a.with(ts)
	if err != nil {
		return session.HostTools{}, fmt.Errorf("\n%w", err)
	}
	return session.HostTools{Host: ts, All: toolset(reg)}, nil
}

// with is the registry of the Agent's tools and ts, and what is wrong with
// ts: then the registry has those nothing is wrong with.
func (a *Agent) with(ts []DynamicTool) (*tools.Registry, error) {
	hosted, wrong := tools.Dynamic(ts, func(namespace, name string) bool {
		return a.reg.Has(namespace, name) || namespace == "" && name == codexapi.ToolSearchTool
	})
	reg, err := registry(append(a.tools[:len(a.tools):len(a.tools)], hosted...))
	if err != nil {
		return a.reg, errors.Join(wrong, err)
	}
	return reg, wrong
}

// goOn starts the session that goes on from r, saved's history, and is
// written by t: Resume's, Fork's or Rollback's. It has the tools its host
// gave it last, which its file keeps (rollout.Saved.HostTools); what its
// host has now, the host may say later, or never.
//
// Of these, one that cannot be used here is left out, with a Warning event
// as the first turn starts, where StartWith refuses to start: a session's
// history is worth having without one of its tools. The file keeps them
// all, for the next time.
func (a *Agent) goOn(ctx context.Context, cfg session.Config, saved *rollout.Saved, r *session.Restored, t threadstore.Thread) *Session {
	cfg.Restored, cfg.Rollout = r, t
	cfg.OutputsFrom = saved.Meta.OutputFolders() // Lesson 92: its own among them
	cfg.HandedOff = saved.Meta.HandedOff         // Lesson 109
	ts := saved.HostTools()
	cfg.HostTools = ts // those too that are not used here: they are the session's
	switch {
	case len(ts) == 0:
	case a.runDynamic == nil:
		cfg.Warnings = append(slices.Clip(cfg.Warnings), fmt.Sprintf(nobodyRuns, names(ts)))
	default:
		reg, err := a.with(ts)
		if err != nil {
			cfg.Warnings = append(slices.Clip(cfg.Warnings), fmt.Sprintf("Tools this session was started with cannot be used here, and are left out:\n%v", err))
		}
		cfg.Engine.SetToolset(toolset(reg))
	}
	return a.start(ctx, cfg, saved.Meta.BaseInstructions) // Lesson 78
}

// nobodyRuns is the warning of a session whose host is gone.
const nobodyRuns = "This session was started by a program with tools of its own, which nobody runs here. The model does not have them: %s."

// names are the names of the tools in ts, the first few.
func names(ts []DynamicTool) string {
	const most = 8
	var all []string
	dynamic.Each(ts, func(ns, fn DynamicTool) { all = append(all, codexapi.QualifiedName(ns.Name, fn.Name)) })
	if n := len(all) - most; n > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(all[:most], ", "), n)
	}
	return strings.Join(all, ", ")
}

// DynamicTools are the tools the session has of its host: those it was
// started with (StartOptions.DynamicTools), or was given last
// (ReplaceDynamicTools, Lesson 67), this time or before it was resumed: a
// host that resumes one learns here what it is to run. A fork's are, to
// begin with, those of the session forked.
func (s *Session) DynamicTools() []DynamicTool { return dynamic.Clone(s.s.Config().HostTools) }

// hosting has Config.RunDynamicTool run the calls of the turn a Run is
// reading, each in a goroutine of its own.
type hosting struct {
	*openCalls
	*hostCalls
	s   *Session
	run func(context.Context, DynamicToolCall) (ToolResult, error)
}

// hostCalls are the calls of a session that the program runs. A turn's are
// over before the turn is, and with Run's ctx, but for those of a script
// that runs on (Lesson 72). They go on when the turn is over, and nobody
// reads the session's events: until a later Run hears that they are over,
// or the session is.
type hostCalls struct {
	mu       sync.Mutex
	open     map[string]*hostCall // by turn and call
	watching bool                 // for the session's end
}

type hostCall struct {
	cancel func()        // ends the program's ctx
	leave  func() bool   // lets go of Run's ctx; false: it has ended, and the call's with it
	over   chan struct{} // closed once nobody waits for the result any more
	cut    chan struct{} // closed if leave was too late: the call's ctx has ended, and it is still waited for
}

func hostKey(turnID, callID string) string { return turnID + " " + callID }

// start is the ctx for the program to work on a call with: it ends once the
// call is over, or until then, if that is not the zero Time, or with run, Run's
// ctx.
func (k *hostCalls) start(run context.Context, key string, until time.Time) (context.Context, *hostCall) {
	c := &hostCall{over: make(chan struct{}), cut: make(chan struct{})}
	var ctx context.Context
	ctx, c.cancel = callContext(context.WithoutCancel(run), until)
	c.leave = context.AfterFunc(run, c.cancel)
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.open == nil {
		k.open = map[string]*hostCall{}
	}
	k.open[key] = c
	return ctx, c
}

// ended says that a call is over, if the program runs it.
func (k *hostCalls) ended(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if c := k.open[key]; c != nil {
		k.end(key, c)
	}
}

func (k *hostCalls) end(key string, c *hostCall) {
	delete(k.open, key)
	c.leave()
	c.cancel()
	close(c.over)
}

// endAll says that all are over.
func (k *hostCalls) endAll() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for key, c := range k.open {
		k.end(key, c)
	}
}

// turnOver says that the turn is over that Run was reading, done being
// closed once its session is. The calls still open are those of scripts:
// they go on without Run's ctx.
func (k *hostCalls) turnOver(done <-chan struct{}) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, c := range k.open {
		if !c.leave() {
			select {
			case <-c.cut: // by a turn before
			default:
				close(c.cut)
			}
		}
	}
	if len(k.open) > 0 && !k.watching {
		k.watching = true
		go func() {
			<-done
			k.endAll()
		}()
	}
}

// put has the program run a call. Its ctx ends when nobody waits for the
// result any more.
func (k *hosting) put(turnID string, m session.DynamicToolCall) {
	if k.run == nil { // a tool of tools.Dynamic among Config.Tools
		k.answer(turnID, m, ToolResult{}, dynamic.ErrNobody)
		return
	}
	ctx, c := k.start(k.ctx, hostKey(turnID, m.CallID), m.Until)
	go func() {
		r, err := k.call(ctx, DynamicToolCall{SessionID: k.s.ID(), TurnID: turnID, CallID: m.CallID, Call: m.Call})
		if err != nil && ctx.Err() != nil {
			// Told to stop, it did. Its error, "context canceled" say, is
			// no news: that the call was cut short, and may be half done,
			// is what the session says of it. But if Run's ctx ended when
			// the turn was over already, nobody stopped the script that
			// made the call: it would wait for ever.
			select {
			case <-c.over:
				return
			case <-c.cut:
			}
		}
		// A result it has is worth handing in even now: whether the call
		// still waits is the session's to say.
		k.answer(turnID, m, r, err)
	}()
}

// call calls the program. A panic of its is a tool's: the model reads it,
// as it does for a tool of Config.Tools.
func (k *hosting) call(ctx context.Context, c DynamicToolCall) (r ToolResult, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("%s panicked: %v", c, v)
		}
	}()
	return k.run(ctx, c)
}

func (k *hosting) answer(turnID string, m session.DynamicToolCall, r ToolResult, failed error) {
	res := session.DynamicToolResponse{TurnID: turnID, CallID: m.CallID, Result: dynamic.Result{Result: r}}
	if failed != nil {
		res.Result = dynamic.Result{Result: ToolResult{Text: failed.Error()}, Failed: true}
	}
	// Not k.ctx: what the tool did is worth knowing though Run's ctx has
	// ended, if the turn has not yet.
	err := k.s.s.RespondDynamicTool(context.Background(), res)
	if errors.Is(err, session.ErrNotWaiting) {
		k.note(fmt.Sprintf("Config.RunDynamicTool: %s is done, but nobody waits for it any more: the model was told that it may have been", m.Call))
	}
}
