package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 67: the host replaces its tools while the session runs. It has
// three places to happen in, and each gets it in its own way:
//
//   - the file gets a line with the new ones, before anything else: what a
//     session resumed has is what this one had;
//   - the config in force gets them: the turn running takes them from there
//     for its next request, and the turns after it start with them;
//   - a call on its way out is held back, if its tool is no longer what the
//     model was told: the host has said so, and is not to be asked for it.
//
// What the host has been asked for already it finishes, and the model reads
// the result as ever: the calls wait by their ids, not by their tools.

// HostTools are the tools of a session's host, and with them all the
// session has.
type HostTools struct {
	// Host are the host's own, as it described them: Config.HostTools.
	Host []dynamic.Tool
	// All are the session's, the host's among them, and what runs them.
	All engine.Toolset
}

// replaceToolsOp is HostTools on their way to the loop, whose answer, on
// reply, says whether they are in force.
type replaceToolsOp struct {
	HostTools
	reply chan error // room for the one answer
}

func (replaceToolsOp) isOp() {}

// ReplaceHostTools puts t in place of the tools the session has, and
// returns once it is done: the next request, of the turn running or of the
// next, has them. No turn starts for it, none is stopped. With an error,
// nothing has changed: the session has the tools it had, and will have
// them when it is resumed.
//
// A request on its way has the old ones, and its reply may call them. Such
// a call is not sent to the host any more, if its tool is gone or is
// another now: the model reads that, and that nothing was done. A call the
// host has already (DynamicToolCall) stays its to answer.
//
// It goes through the submission queue, as Codex's
// Op::ReplaceDynamicTools does, and so after what was submitted before.
// Codex sends the host the old tools' calls all the same ("preserving
// in-flight calls", core/src/codex_thread.rs).
func (s *Session) ReplaceHostTools(ctx context.Context, t HostTools) error {
	reply := make(chan error, 1)
	if err := s.send(ctx, submission{id: s.nextID(), op: replaceToolsOp{t, reply}}); err != nil {
		return err
	}
	refused, err := answer(s, reply)
	if err != nil {
		return err
	}
	return refused
}

// replaceHostTools does it, in the loop: the file first. The other way
// round, a write that fails would leave a session that has one set of tools
// now, and another when it is resumed; and the model may have used the new
// ones by then.
func (s *Session) replaceHostTools(ctx context.Context, t HostTools) error {
	cur := s.cfg.Load()
	if sameHostTools(cur.HostTools, t.Host) {
		return nil // a host that says what it has whenever it connects costs nothing
	}
	if err := cur.Engine.ToolChoice.Check(t.All.Tools); err != nil {
		return fmt.Errorf("session: the tools stay as they were: %w", err)
	}
	if err := s.writeHostTools(cur.HostTools, t.Host); err != nil {
		return fmt.Errorf("session: the tools stay as they were: %w", err)
	}
	s.host.replace(t.Host, func() { s.publishTools(t) })
	s.warnings = nil // what there was to say of the tools it was opened with
	if s.active == nil && s.warm != nil {
		// Whoever had the model get ready for the next turn had it get
		// ready with the old tools, at the head of the request: none of it
		// would serve. Again, then (Lesson 33). Told of in the conversation
		// (Lesson 85), all of it would, and this is for the new ones.
		s.warm.stop()
		s.prewarm(ctx)
	}
	return nil
}

// sameHostTools says whether a and b are the same in a file, and to the
// model: read back from one, a schema has lost its white space.
func sameHostTools(a, b []dynamic.Tool) bool {
	x, err := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err == nil && err2 == nil && len(a) == len(b) && bytes.Equal(x, y)
}

// writeHostTools writes to the file, if there is one, that the host's
// tools are ts from here on, and were old. If that fails, the line is not
// lost: it waits in the Recorder, and goes to the file with the next one
// that does. So the old ones go in line behind it, and whichever of the two
// the file gets to have last is what the session has. Codex leaves the
// line, and tells the host: "A persistence error can leave the durable
// result indeterminate; retry the same replacement before continuing".
func (s *Session) writeHostTools(old, ts []dynamic.Tool) error {
	if s.rec == nil {
		return nil
	}
	err := s.rec.Append(rollout.ToolsReplaced(s.id, ts))
	if err != nil {
		_ = s.rec.Append(rollout.ToolsReplaced(s.id, old))
	}
	return err
}

// publishTools puts in force a copy of the config in force with t's tools,
// as publish does settings: a Refresh may come in between.
func (s *Session) publishTools(t HostTools) {
	for {
		cur := s.cfg.Load()
		next := *cur
		next.Engine.SetToolset(t.All)
		next.HostTools = t.Host
		next.toolsets++
		if s.cfg.CompareAndSwap(cur, &next) {
			return
		}
	}
}

// hostGate stands between the calls of a turn and the host: a call goes
// out, or the tools are replaced, one at a time. So once ReplaceHostTools
// has returned, no call to a tool that went goes out.
type hostGate struct {
	mu sync.Mutex
	// ever are the names of the tools the host has had in this session,
	// from its first turn on, also before it was resumed; and of all the
	// session told the model of by then, the host's or not (Lesson 85).
	ever map[string]bool
}

func (g *hostGate) replace(ts []dynamic.Tool, publish func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.add(ts)
	publish()
}

// add notes the names of ts. g.mu is held, or nobody else has g yet.
func (g *hostGate) add(ts []dynamic.Tool) {
	if g.ever == nil {
		g.ever = map[string]bool{}
	}
	dynamic.Each(ts, func(ns, fn dynamic.Tool) { g.ever[codexapi.QualifiedName(ns.Name, fn.Name)] = true })
}

// told notes the names of the tools the model was told of before: a program that
// resumes the session may have fewer of its own. Nobody else has g yet.
func (g *hostGate) told(names []string) {
	for _, name := range names {
		g.ever[name] = true
	}
}

// gone says whether the host had the function name of namespace, and has
// it no more (tools.Turn.Gone). One it never had is not gone; nor is one it
// has just given the session, which the model called by a guess, or by what
// the user said, in reply to a request that did not have it yet.
func (g *hostGate) gone(namespace, name string, now func() *Config) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.ever[codexapi.QualifiedName(namespace, name)] && toolOf(now().Engine.Tools, namespace, name) == nil
}

// pass lets call c out to the host, if its tool, described among given to
// the model that made it, is there still, and the same: until release, it
// stays so. release may be called more than once.
func (g *hostGate) pass(c dynamic.Call, given []codexapi.Tool, now func() *Config) (release func(), err error) {
	g.mu.Lock()
	release = sync.OnceFunc(g.mu.Unlock)
	was, is := toolOf(given, c.Namespace, c.Name), toolOf(now().Engine.Tools, c.Namespace, c.Name)
	switch {
	case is == nil:
		err = dynamic.ErrGone
	case was != nil && (!sameTool(*was, *is) || !bytes.Equal(was.FullParameters, is.FullParameters)):
		err = dynamic.ErrChanged
	}
	if err != nil {
		release()
	}
	return release, err
}

// toolOf is the function name of namespace among ts; nil: none.
func toolOf(ts []codexapi.Tool, namespace, name string) *codexapi.Tool {
	for i := range ts {
		if ts[i].Type == "namespace" {
			if ts[i].Name != namespace {
				continue
			}
			if fn := toolOf(ts[i].Tools, "", name); fn != nil {
				return fn
			}
		} else if namespace == "" && ts[i].Name == name {
			return &ts[i]
		}
	}
	return nil
}

// sameTool says whether a and b tell the model the same. Whether it has to
// look for the tool is not part of that.
func sameTool(a, b codexapi.Tool) bool {
	a.DeferLoading, b.DeferLoading = false, false
	x, err := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err == nil && err2 == nil && bytes.Equal(x, y)
}

// requestTools are the tools of the request a turn is at: what the views
// of the history go by. Only the turn's goroutine touches them, and no call
// runs while it changes them.
type requestTools struct {
	now, later []codexapi.Tool
	// declared: the history has them, and is told when they change. Lesson 85.
	declared bool
	// whole: exec is given anew when one of the tools in it changes. Lesson 86.
	whole bool
}

// has says whether the model may call the tool name just like that: not from a script, and
// without looking for it first. Lesson 106.
func (r *requestTools) has(name string) bool {
	return slices.ContainsFunc(r.now, func(t codexapi.Tool) bool { return t.Type != "namespace" && t.Name == name })
}

// forTools is the history as a request with the tools of req reads it:
// searchesView, then loadsView, if they are not in it. The tools may change from
// one request of a turn to the next, and the view with them.
type forTools struct {
	engine.History
	req *requestTools
}

func (v forTools) ForPrompt() []codexapi.Item {
	h := searchesView{History: v.History, tools: v.req.now} // Lesson 63
	if v.req.declared {
		// Lesson 85: tool_search is in the history too, from where it was given
		// on, and so are the tools a search found that are others by now, or
		// gone. Nothing that was sent is changed.
		return h.ForPrompt()
	}
	return declared.Without(loadsView{History: h, tools: v.req.now, later: v.req.later}.ForPrompt()) // Lessons 65 and 85
}

// retool is the engine.Config.Retool of a turn that started with the tools
// of tc.cfg, req's: the tools of the config in force, if they were replaced
// since it was last asked, made ready for the turn's model as those it
// started with were. All else is the turn's own to its end (Lesson 23).
func (tc *turnContext) retool(req *requestTools, warn func(error)) func() *engine.Toolset {
	seen := tc.cfg.toolsets
	return func() *engine.Toolset {
		now := tc.inForce()
		if now.toolsets == seen {
			return nil
		}
		seen = now.toolsets
		c := tc.cfg
		c.Engine.SetToolset(now.Engine.Toolset())
		cfg, b, err := c.requests(c.model())
		warn(err)
		req.now, req.later = cfg.Tools, b.later
		tc.given = c.Engine.Tools
		ts := knowing(cfg.Toolset(), b)
		return &ts
	}
}

// gone is the tools.Turn.Gone of the turn.
func (tc *turnContext) gone(namespace, name string) bool {
	return tc.host.gone(namespace, name, tc.inForce)
}

// knowing is ts, whose calls know of the tools b, those the model was not
// given (tools.Turn.Deferred), and those its scripts have (Scriptable): the
// turn's context says how that was as the turn started.
func knowing(ts engine.Toolset, b besides) engine.Toolset {
	in := func(ctx context.Context) context.Context {
		t := tools.TurnOf(ctx)
		t.Scriptable, t.Deferred = b.scripts, b.later
		return tools.WithTurn(ctx, t)
	}
	if run := ts.RunTool; run != nil {
		ts.RunTool = func(ctx context.Context, c codexapi.Item) string { return run(in(ctx), c) }
	}
	if run := ts.RunCall; run != nil {
		ts.RunCall = func(ctx context.Context, c codexapi.Item) (string, bool) { return run(in(ctx), c) }
	}
	if run := ts.RunOutput; run != nil {
		ts.RunOutput = func(ctx context.Context, c codexapi.Item) (codexapi.Result, bool) { return run(in(ctx), c) }
	}
	return ts
}

// asNow is it, a search's result in the history, with the tools it gave
// the model as they are now, later being those there are to find: one that
// was replaced is the new one, one that is gone is left out. Else the model
// goes on calling the tool it found, the way it was. A result none of whose
// tools changed is the same, byte for byte.
//
// Codex leaves them in, and the model reads "unsupported call" when it
// tries (context_manager/normalize.rs looks at the pairs alone).
func asNow(it codexapi.Item, later []codexapi.Tool) codexapi.Item {
	loaded := it.LoadedTools()
	if len(loaded) == 0 {
		return it
	}
	same := true
	var ts []codexapi.Tool
	for _, t := range loaded {
		if t.Type != "namespace" {
			is := toolOf(later, "", t.Name)
			if is != nil {
				ts = append(ts, *is)
			}
			same = same && is != nil && sameTool(t, *is)
			continue
		}
		i := slices.IndexFunc(later, func(l codexapi.Tool) bool { return l.Type == "namespace" && l.Name == t.Name })
		if i < 0 {
			same = false
			continue
		}
		ns := codexapi.NamespaceTool(t.Name, later[i].Description)
		same = same && t.Description == ns.Description
		for _, fn := range t.Tools {
			is := toolOf(later[i].Tools, "", fn.Name)
			if is != nil {
				ns.Tools = append(ns.Tools, *is)
			}
			same = same && is != nil && sameTool(fn, *is)
		}
		if len(ns.Tools) > 0 {
			ts = append(ts, ns)
		}
	}
	if same {
		return it
	}
	return it.WithLoadedTools(ts)
}
