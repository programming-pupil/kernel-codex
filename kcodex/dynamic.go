package kcodex

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	// come after Config.Tools in the requests, so that sessions with
	// different ones still share the start of the server's cache.
	// Session.ReplaceDynamicTools puts others in their place, later.
	DynamicTools []DynamicTool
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
	cfg.HostTools = ts.Host
	cfg.Engine.SetToolset(ts.All)
	cfg.Rollout = a.thread(&cfg, ts.Host)
	s := a.start(ctx, cfg)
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
// it was given last. It says nothing to the model: a program that wants it
// to know tells it, with the user's next message, or Steer.
//
// It costs: the tools are at the head of every request, and nothing after
// them comes from the server's cache the first time. Tools left for the
// model to look for (Config.ToolSearchFrom) are not at the head: one that
// takes the place of another costs nothing, if the sources stay as they
// are, and the number of tools; or, if the model had found the old one,
// what comes after that.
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
	ts := saved.HostTools()
	cfg.HostTools = ts // those too that are not used here: they are the session's
	switch {
	case len(ts) == 0:
	case a.runDynamic == nil:
		cfg.Warnings = []string{fmt.Sprintf(nobodyRuns, names(ts))}
	default:
		reg, err := a.with(ts)
		if err != nil {
			cfg.Warnings = []string{fmt.Sprintf("Tools this session was started with cannot be used here, and are left out:\n%v", err)}
		}
		cfg.Engine.SetToolset(toolset(reg))
	}
	return a.start(ctx, cfg)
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
	s   *Session
	run func(context.Context, DynamicToolCall) (ToolResult, error)
}

// put has the program run a call. Its ctx ends when nobody waits for the
// result any more.
func (k *hosting) put(turnID string, m session.DynamicToolCall) {
	if k.run == nil { // a tool of tools.Dynamic among Config.Tools
		k.answer(turnID, m, ToolResult{}, dynamic.ErrNobody)
		return
	}
	ctx := k.begin(m.CallID, m.Within)
	go func() {
		r, err := k.call(ctx, DynamicToolCall{SessionID: k.s.ID(), TurnID: turnID, CallID: m.CallID, Call: m.Call})
		if err != nil && ctx.Err() != nil {
			// Told to stop, it did. Its error, "context canceled" say, is
			// no news: that the call was cut short, and may be half done,
			// is what the session says of it.
			return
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
