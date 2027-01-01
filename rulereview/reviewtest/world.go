// Package reviewtest makes sessions for tests of package rulereview: a made-up user works in a
// made-up project for a while, commands come up, and each is decided as it is in a session: by
// the door of package tools, with the rules there are then, and by what the user says. Nothing
// runs. The files are written by package rollout and threadstore, so they are as kcodex's are;
// and what was said is written down a second time, for a test to compare.
package reviewtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// World is the user's kcodex home and their project.
type World struct {
	Home, Root string
	Now        time.Time
	Shell      string
	Said       []Said // what was decided, each time once, as it came
	Store      *threadstore.Local

	calls int
}

// Said is one decision.
type Said struct {
	Session, Text string
	Cwd, Dir      string // where the session worked, and where in it, if the call says so
	By            approval.By
	Decision      approval.Decision
	At            time.Time
	Rules         []string // of a command that rules let run, or stopped
}

// New is a world with nothing in it yet but its folders. root is a repository.
func New(home, root string, now time.Time) *World {
	w := &World{Home: home, Root: root, Now: now, Shell: "/bin/zsh"}
	must(os.MkdirAll(filepath.Join(home, "rules"), 0o700))
	w.Write(filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	store, err := threadstore.NewLocal(filepath.Join(home, rollout.SubDir), threadstore.LocalOptions{Now: func() time.Time { return w.Now }})
	must(err)
	w.Store = store
	return w
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// Write writes a file, as of now.
func (w *World) Write(path, text string) {
	must(os.MkdirAll(filepath.Dir(path), 0o700))
	must(os.WriteFile(path, []byte(text), 0o600))
	must(os.Chtimes(path, w.Now, w.Now))
}

// Rules writes the user's own rules, one for each of lines: allow git status.
func (w *World) Rules(lines ...string) {
	w.Write(filepath.Join(w.Home, "rules", "default.rules"), RulesText(lines...))
}

// RulesText is a file with a rule for each of lines: what it says, and its words, of which one may be a|b.
func RulesText(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		says, rest, _ := strings.Cut(l, " ")
		var pattern []string
		for _, w := range strings.Fields(rest) {
			if these := strings.Split(w, "|"); len(these) > 1 {
				all, _ := json.Marshal(these)
				pattern = append(pattern, string(all))
				continue
			}
			pattern = append(pattern, fmt.Sprintf("%q", w))
		}
		fmt.Fprintf(&b, "prefix_rule([%s], decision = %q)\n", strings.Join(pattern, ", "), says)
	}
	return b.String()
}

// SavedPath is where kcodex keeps what the user said yes to from now on.
func (w *World) SavedPath() string { return remember.Path(filepath.Join(w.Home, "rules"), w.Root) }

// Saved opens it.
func (w *World) Saved() *remember.File {
	f, err := remember.Open(w.SavedPath(), w.Root)
	must(err)
	return f
}

// wrote are the rules the user wrote.
func (w *World) wrote() *execpolicy.Policy {
	path := filepath.Join(w.Home, "rules", "default.rules")
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &execpolicy.Policy{}
	}
	must(err)
	p, err := execpolicy.Read(path, string(b))
	must(err)
	return p
}

// Session is one that is open.
type Session struct {
	w      *World
	ID     string
	Cwd    string
	thread threadstore.Thread
	rules  *execpolicy.Policy
	saved  *remember.File
	agreed map[string]bool
	turn   int
	Yolo   bool // nobody is asked, and nobody writes that down

	Shell   string            // the one that the model has its commands run in; "": it names none
	Origins []approval.Origin // the words in its commands that the user never said
}

// Open starts a session in the folder dir of the project.
func (w *World) Open(dir string) *Session {
	s := &Session{w: w, ID: ids.NewV7(), Cwd: filepath.Join(w.Root, dir)}
	th, err := w.Store.Create(rollout.SessionMeta{ID: s.ID, Cwd: s.Cwd, Originator: "kcodex", Source: "exec", ModelProvider: "openai"})
	must(err)
	s.begin(th)
	return s
}

// OpenAt is Open, somewhere else.
func (w *World) OpenAt(cwd string) *Session {
	s := &Session{w: w, ID: ids.NewV7(), Cwd: cwd}
	th, err := w.Store.Create(rollout.SessionMeta{ID: s.ID, Cwd: cwd, Originator: "kcodex", Source: "exec", ModelProvider: "openai"})
	must(err)
	s.begin(th)
	return s
}

func (s *Session) begin(th threadstore.Thread) {
	s.thread, s.rules, s.saved, s.agreed = th, s.w.wrote(), s.w.Saved(), map[string]bool{}
	must(th.Persist())
}

// Turn starts the next turn.
func (s *Session) Turn() {
	if s.turn > 0 {
		s.event("task_complete")
	}
	s.turn++
	s.event("task_started")
}

func (s *Session) event(typ string) {
	must(s.thread.Append(rollout.Item{Type: rollout.EventMsgLine, Payload: map[string]string{"type": typ, "turn_id": fmt.Sprint(s.turn)}}))
}

// What the user may say; Nobody is none of it: there is nobody to ask. Late: nobody answers in time.
const (
	Yes        = "y"
	ForSession = "a"
	FromNow    = "p"
	No         = "n"
	Stop       = "q"
	Nobody     = "-"
	Late       = "…"
)

// Run has the model call for line, in the folder dir of where the session works, and the user say say, if
// they are asked. It says who decided.
func (s *Session) Run(line, say string) approval.By { return s.RunIn("", line, say) }

// RunIn is Run, in dir.
func (s *Session) RunIn(dir, line, say string) approval.By {
	if s.turn == 0 {
		s.Turn()
	}
	w := s.w
	w.calls++
	w.Now = w.Now.Add(7 * time.Second)
	call, turn := fmt.Sprintf("call_%d", w.calls), fmt.Sprint(s.turn)
	item := callIn(s.Shell, call, line, dir)
	must(s.thread.Append(rollout.Item{Type: rollout.ResponseItemLine, Payload: item}))
	if s.Yolo {
		return ""
	}
	r := Ask(s.Cwd, w.Home, w.Shell, s.rules, s.saved.Rules(), item)
	if r.Kind == "" {
		return ""
	}
	r.Origins = s.Origins
	a := approval.Answer{Decision: approval.Approved, By: approval.ByUser}
	id := "q_" + call
	switch keys := r.Keys(); {
	case r.Need == approval.Free && len(r.Rules) > 0:
		id, a.By = "", approval.ByRule
	case r.Need == approval.Free:
		id, a.By = "", approval.ByReadOnly
	case r.Need == approval.Forbidden:
		id, a.By, a.Decision = "", approval.ByRule, approval.Denied
	case len(keys) > 0 && !slices.ContainsFunc(keys, func(k string) bool { return !s.agreed[k] }):
		id, a.By, a.Decision = "", approval.BySession, approval.ApprovedForSession
	case say == Nobody:
		id, a.By, a.Decision = "", approval.ByNobody, approval.Denied
	default:
		must(s.thread.Append(rollout.ApprovalRequested(turn, id, call, r)))
		w.Now = w.Now.Add(3 * time.Second)
		switch say {
		case Yes:
		case ForSession:
			a.Decision = approval.ApprovedForSession
			for _, k := range keys {
				s.agreed[k] = true
			}
		case FromNow:
			if len(r.Keep) == 0 {
				break // there is none to be had: it is a yes for once
			}
			a.Decision = approval.ApprovedFromNowOn
			a.Kept = s.keep(r, call)
		case No:
			a.Decision = approval.Denied
		case Stop:
			a.Decision = approval.Abort
		case Late:
			a.Decision, a.By = approval.Denied, approval.ByTimeout
		default:
			panic("the user says " + say)
		}
	}
	must(s.thread.Append(rollout.ApprovalResolved(turn, id, call, r, a)))
	if a.By != approval.ByReadOnly {
		one := Said{Session: s.ID, Text: line, Cwd: s.Cwd, Dir: dir, By: a.By, Decision: a.Decision, At: w.Now}
		for _, h := range r.Rules {
			one.Rules = append(one.Rules, h.Rule)
		}
		w.Said = append(w.Said, one)
	}
	return a.By
}

// Call is the model's call for line, in dir; "": where the session works.
func Call(id, line, dir string) codexapi.Item { return callIn("", id, line, dir) }

func callIn(shell, id, line, dir string) codexapi.Item {
	args := map[string]string{"cmd": line}
	if shell != "" {
		args["shell"] = shell
	}
	if dir != "" {
		args["workdir"] = dir
	}
	b, err := json.Marshal(args)
	must(err)
	return codexapi.Item{Type: "function_call", Name: "exec_command", CallID: id, Arguments: string(b)}
}

// Script has the model call exec with a script that calls for line in the folder dir, and nobody is asked. The file has the
// script then, and of line no more than that.
func (s *Session) Script(dir, line string) {
	if s.turn == 0 {
		s.Turn()
	}
	s.w.calls++
	s.w.Now = s.w.Now.Add(7 * time.Second)
	code := fmt.Sprintf("text(await tools.exec_command({cmd: %q, workdir: %q}))", line, dir)
	must(s.thread.Append(rollout.Item{Type: rollout.ResponseItemLine, Payload: codexapi.Item{Type: "custom_tool_call", Name: "exec", CallID: fmt.Sprintf("call_%d", s.w.calls), Input: code}}))
}

// Offered says whether the user could say yes from now on to line, where the session works.
func (s *Session) Offered(line string) bool {
	return len(Ask(s.Cwd, s.w.Home, s.w.Shell, s.rules, s.saved.Rules(), Call("call", line, "")).Keep) > 0
}

// keep keeps what the user was offered, on the day it is in this world.
func (s *Session) keep(r approval.Request, call string) string {
	var words [][]string
	for _, o := range r.Keep {
		words = append(words, o.Words)
	}
	was, _ := os.ReadFile(s.saved.Path())
	place, err := s.saved.Keep(words, remember.From{Session: s.ID, Call: call})
	must(err)
	b, err := os.ReadFile(place)
	must(err)
	head, more := string(b[:len(was)]), string(b[len(was):])
	s.w.Write(place, head+strings.ReplaceAll(more, "from now on: "+time.Now().Format(time.DateOnly), "from now on: "+s.w.Now.Format(time.DateOnly)))
	return place
}

// Ask is what the door says of item, a call of exec_command, in a session that works in cwd.
func Ask(cwd, home, shell string, rules, kept *execpolicy.Policy, item codexapi.Item) approval.Request {
	t := tools.Turn{Cwd: cwd, Home: home, Terminals: unifiedexec.NewManager(), Shell: usershell.Commands{User: usershell.Shell{Path: shell}}, Looks: readonly.Known,
		Rules: rules, Kept: func() *execpolicy.Policy { return kept }, Keeps: remember.Known}
	return exec.Approval(tools.WithTurn(context.Background(), t), item)
}

var exec = tools.MustRegistry(tools.ExecCommand())

// End closes the session.
func (s *Session) End() {
	if s.turn > 0 {
		s.event("task_complete")
	}
	must(s.thread.Close())
}

// Fork goes on from the session in another one, which has the lines of this one once more in its file, if copied, or
// says where they are.
func (s *Session) Fork(copied bool) *Session {
	f := &Session{w: s.w, ID: ids.NewV7(), Cwd: s.Cwd, turn: s.turn}
	_, th, err := s.w.Store.Fork(threadstore.ForkParams{ID: s.ID, Copy: copied, Meta: rollout.SessionMeta{ID: f.ID, Cwd: f.Cwd, Originator: "kcodex", Source: "exec", ModelProvider: "openai"}})
	must(err)
	f.begin(th)
	return f
}

// RollBack takes the last n turns of the session back, which has to be over, and goes on with it.
func (s *Session) RollBack(n int) *Session {
	_, err := s.w.Store.Rollback(threadstore.RollbackParams{ID: s.ID, Turns: n})
	must(err)
	_, th, err := s.w.Store.Resume(s.ID)
	must(err)
	r := &Session{w: s.w, ID: s.ID, Cwd: s.Cwd, turn: s.turn - n}
	r.begin(th)
	return r
}

// Resume goes on with the session, which has to be over.
func (s *Session) Resume() *Session {
	_, th, err := s.w.Store.Resume(s.ID)
	must(err)
	r := &Session{w: s.w, ID: s.ID, Cwd: s.Cwd, turn: s.turn}
	r.begin(th)
	return r
}

// Forget is that s was deleted, if nothing was made of it: nobody can know what was said there.
func (s *Session) Forget() {
	must(s.w.Store.Delete(s.ID))
	s.w.Said = slices.DeleteFunc(s.w.Said, func(one Said) bool { return one.Session == s.ID })
}

// Compress has the files of all sessions compressed, as if they were cold.
func (w *World) Compress() {
	_, err := rollout.Compress(context.Background(), w.Store.Dir(), rollout.CompressOptions{MinAge: time.Nanosecond})
	must(err)
}
