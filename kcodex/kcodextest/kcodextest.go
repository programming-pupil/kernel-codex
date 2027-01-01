// Package kcodextest starts a whole kcodex for a test: a session of the
// facade over a fake model, a directory of files for its tools, and a
// record of what happened, printed when the test fails. The fake is
// modeltest behind the model interface, or apitest on a local port with
// the real HTTP client in front: one script, either layer.
//
// Codex's tests start a whole Codex the same way: test_codex() makes a
// TestCodex with a temporary home and working directory, a dummy key and
// a mock server (core/tests/common/test_codex.rs).
package kcodextest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Layer is where the fake sits.
type Layer int

const (
	// Engine: modeltest stands in for the model, behind its interface. No
	// port, no HTTP; it runs under testing/synctest.
	Engine Layer = iota
	// HTTP: apitest stands in for the API, on a local port. The HTTP
	// client, the SSE reader and the idle timeout are kcodex's own.
	HTTP
	// Chat: apitest stands in for a server that speaks Chat Completions
	// only, and the model is model.Chat. Not in Layers: a test that reads
	// what only Responses carries (a summary, a phase) does not hold
	// there. Lesson 31.
	Chat
)

// Layers are both, to run a test at each: for _, l := range Layers.
var Layers = []Layer{Engine, HTTP}

func (l Layer) String() string {
	switch l {
	case HTTP:
		return "http"
	case Chat:
		return "chat"
	}
	return "engine"
}

// Options say what to start. The zero value is the Engine layer, no
// files, and the facade's defaults.
type Options struct {
	Layer Layer
	// Files are written into the directory before the session starts:
	// name, relative to it, to content.
	Files map[string]string
	// Config is the facade's, as the test wants it. Its Model, APIKey and
	// BaseURL are the fake's; an empty ModelName is "fake"; no Tools are
	// read_file and list_dir in the directory.
	Config kcodex.Config
	// Timeout ends a Run that takes longer, and fails the test; 0 means
	// 10 seconds.
	Timeout time.Duration
	// Resume, if set, is a session's file read back (rollout.Open): the
	// session goes on from it (Agent.Resume), instead of a new one.
	// Lesson 39.
	Resume *rollout.Saved
	// Start is what the session starts with besides (Agent.StartWith); a
	// session resumed has its own. Lesson 66.
	Start kcodex.StartOptions
}

// Harness is one kcodex session, ready to run turns.
type Harness struct {
	Session *kcodex.Session
	// Dir is the directory the tools work in.
	Dir string
	// API is the fake API at the HTTP layer, nil at the Engine layer: what
	// each request carried besides its prompt, headers and all.
	API *apitest.Server

	t       testing.TB
	timeout time.Duration
	prompts func() []model.Prompt
	metas   func() []*model.Metadata
	tokens  func() []string
	began   time.Time

	mu      sync.Mutex
	logs    []string
	events  []kcodex.Event
	changed chan struct{} // closed, and made anew, when an event comes
}

// New starts a session at layer l whose model answers with the script.
func New(t testing.TB, l Layer, script ...modeltest.Reply) *Harness {
	t.Helper()
	return NewWith(t, Options{Layer: l}, script...)
}

// NewWith starts a session as o says, whose model answers with the
// script. The session is closed when the test ends. If the test failed,
// the record of the turns and the requests the model got go to its log.
func NewWith(t testing.TB, o Options, script ...modeltest.Reply) *Harness {
	t.Helper()
	h := &Harness{t: t, Dir: t.TempDir(), timeout: o.Timeout, began: time.Now(), changed: make(chan struct{})}
	if h.timeout == 0 {
		h.timeout = 10 * time.Second
	}
	// Cleanups run last first: this one runs after the session is closed
	// and the fake has checked its script, so it sees those failures too.
	t.Cleanup(func() {
		if t.Failed() && h.prompts != nil {
			t.Logf("kcodextest: what happened (%s layer):\n%s\nthe requests:\n%s",
				o.Layer, h.Timeline(), modeltest.Snapshot(h.Prompts()))
		}
	})
	for name, content := range o.Files {
		path := filepath.Join(h.Dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := o.Config
	switch o.Layer {
	case HTTP:
		s := apitest.New(t, script...)
		cfg.Model, cfg.APIKey, cfg.BaseURL, h.prompts = nil, "test", s.URL(), s.Prompts
		h.API, h.metas, h.tokens = s, func() []*model.Metadata { return sentMetas(s) }, func() []string { return sentTokens(s) }
	case Chat:
		s := apitest.New(t, script...)
		s.Chat()
		cfg.Model = model.Chat{Client: &codexapi.Client{BaseURL: s.URL(), APIKey: "test", RequestID: ids.NewV7}}
		h.API, h.prompts = s, s.Prompts
		h.metas, h.tokens = func() []*model.Metadata { return sentMetas(s) }, func() []string { return sentTokens(s) }
	default:
		m := modeltest.New(t, script...)
		cfg.Model, h.prompts, h.metas, h.tokens = m, m.Prompts, m.Metas, m.TurnStates
	}
	if cfg.ModelName == "" {
		cfg.ModelName = "fake"
	}
	if cfg.Tools == nil {
		root, err := os.OpenRoot(h.Dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		cfg.Tools = []kcodex.Tool{kcodex.ReadFile(root), kcodex.ListDir(root)}
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if o.Resume != nil {
		if h.Session, err = a.Resume(context.Background(), o.Resume); err != nil {
			t.Fatal(err)
		}
	} else if h.Session, err = a.StartWith(context.Background(), o.Start); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Session.Close() })
	return h
}

// Run runs one turn and waits for it, failing the test if it takes longer
// than the timeout.
func (h *Harness) Run(prompt string) (kcodex.Result, error) {
	h.t.Helper()
	return h.Start(context.Background(), prompt).Wait()
}

// Turn is a turn running in the background.
type Turn struct {
	h    *Harness
	done chan struct{}
	res  kcodex.Result
	err  error
}

// Start runs one turn in the background: the test steers into it, or ends
// ctx to interrupt it, then waits for it.
func (h *Harness) Start(ctx context.Context, prompt string) *Turn {
	turn := &Turn{h: h, done: make(chan struct{})}
	h.note("run %q", prompt)
	go func() {
		defer close(turn.done)
		turn.res, turn.err = h.Session.Run(ctx, prompt, h.event)
		if turn.err != nil {
			h.note("→ error: %v", turn.err)
		} else {
			h.note("→ %q after %d requests", turn.res.LastMessage, turn.res.Requests)
		}
	}()
	return turn
}

// Wait waits for the turn to end, failing the test if it takes longer
// than the timeout.
func (turn *Turn) Wait() (kcodex.Result, error) {
	turn.h.t.Helper()
	select {
	case <-turn.done:
		return turn.res, turn.err
	case <-time.After(turn.h.timeout):
		turn.h.t.Fatalf("kcodextest: the turn did not end in %v", turn.h.timeout)
		return kcodex.Result{}, nil
	}
}

// WaitFor waits until the session has reported an event that match
// says yes to, since the harness started, and returns it; it fails the
// test after the timeout. A gate says the reply got to a point, not that
// the turn has handled what came before it: a test that acts on what the
// turn did waits for the turn's event. Codex's tests wait the same way
// (wait_for_event in core/tests/common/lib.rs).
func (h *Harness) WaitFor(what string, match func(kcodex.Event) bool) kcodex.Event {
	h.t.Helper()
	deadline := time.After(h.timeout)
	for seen := 0; ; {
		h.mu.Lock()
		events, changed := h.events, h.changed
		h.mu.Unlock()
		for ; seen < len(events); seen++ {
			if match(events[seen]) {
				return events[seen]
			}
		}
		select {
		case <-changed:
		case <-deadline:
			h.t.Fatalf("kcodextest: no %s in %v", what, h.timeout)
			return nil
		}
	}
}

func (h *Harness) event(ev kcodex.Event) {
	h.note("%s", describe(ev))
	h.mu.Lock()
	h.events = append(h.events, ev)
	close(h.changed)
	h.changed = make(chan struct{})
	h.mu.Unlock()
}

// Steer steers text into the turn running.
func (h *Harness) Steer(text string) error {
	h.note("steer %q", text)
	return h.Session.Steer(context.Background(), text)
}

// Prompts are the requests the model got, oldest first, at either layer.
func (h *Harness) Prompts() []model.Prompt { return h.prompts() }

// Metas is who asked, request by request, in the order of Prompts: the
// Meta each prompt had at the Engine layer, read back from each request's
// client_metadata at the HTTP layer. Lesson 30.
func (h *Harness) Metas() []*model.Metadata { return h.metas() }

// TurnStates is the sticky routing token each request carried, in the
// order of Prompts: "" for none. Lesson 30.
func (h *Harness) TurnStates() []string { return h.tokens() }

// sentTokens reads the sticky routing token of each request s got from
// its headers.
func sentTokens(s *apitest.Server) []string {
	var out []string
	for _, r := range s.Requests() {
		out = append(out, r.Header.Get(codexapi.TurnStateHeader))
	}
	return out
}

// sentMetas reads the Meta of each request s got back from its
// client_metadata: nil for a request that had none.
func sentMetas(s *apitest.Server) []*model.Metadata {
	var out []*model.Metadata
	for _, r := range s.Requests() {
		cm := r.ClientMetadata
		if cm == nil && r.Chat != nil {
			cm = headerMetadata(r.Header) // Lesson 31
		}
		if cm == nil {
			out = append(out, nil)
			continue
		}
		m := &model.Metadata{InstallationID: cm[codexapi.InstallationIDKey],
			SessionID: cm["session_id"], ThreadID: cm["thread_id"], TurnID: cm["turn_id"],
			WindowID: cm[codexapi.WindowIDHeader]}
		var turn map[string]string // the turn's metadata: kcodex's keys, then the program's own
		_ = json.Unmarshal([]byte(cm[codexapi.TurnMetadataHeader]), &turn)
		for _, k := range []string{"installation_id", "session_id", "thread_id", "turn_id", "window_id", "request_kind"} {
			delete(turn, k)
		}
		if len(turn) > 0 {
			m.Extra = turn
		}
		out = append(out, m)
	}
	return out
}

// headerMetadata is the client_metadata a Chat Completions request would
// have carried, read back from its headers: Chat sends the metadata in
// the headers only. nil if they have none.
func headerMetadata(h http.Header) map[string]string {
	raw := h.Get(codexapi.TurnMetadataHeader)
	var turn map[string]string
	if raw == "" || json.Unmarshal([]byte(raw), &turn) != nil {
		return nil
	}
	return map[string]string{codexapi.InstallationIDKey: turn["installation_id"], "session_id": turn["session_id"],
		"thread_id": turn["thread_id"], "turn_id": turn["turn_id"],
		codexapi.WindowIDHeader: turn["window_id"], codexapi.TurnMetadataHeader: raw}
}

// Snapshot checks the requests the model got against the snapshot name
// in the test's testdata/snapshots (modeltest.MatchSnapshot).
func (h *Harness) Snapshot(name string) {
	h.t.Helper()
	modeltest.MatchSnapshot(h.t, name, h.Prompts())
}

// Timeline is what happened so far, a line each, with the time since the
// harness started: the turns run, the events they reported, the input
// steered in, how each turn ended.
func (h *Harness) Timeline() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.logs, "\n")
}

func (h *Harness) note(format string, args ...any) {
	line := fmt.Sprintf("%8.3fs  ", time.Since(h.began).Seconds()) + fmt.Sprintf(format, args...)
	h.mu.Lock()
	h.logs = append(h.logs, line)
	h.mu.Unlock()
}

// madeBy says that a call was made by another, the call parent. Lesson 70.
func madeBy(parent string) string {
	if parent == "" {
		return ""
	}
	return parent + " > "
}

// describe is one event on a line.
func describe(ev kcodex.Event) string {
	switch ev := ev.(type) {
	case kcodex.RequestSent:
		return fmt.Sprintf("request %d sent: %d items", ev.N, len(ev.Input))
	case kcodex.ItemReceived:
		return fmt.Sprintf("request %d: %s", ev.N, item(ev.Item))
	case kcodex.ReplyReceived:
		more := ""
		if ev.FollowUp {
			more = ", another request to come"
		}
		return fmt.Sprintf("request %d: reply complete%s", ev.N, more)
	case kcodex.ToolWriting: // Lesson 56
		return fmt.Sprintf("the model is writing %s: %s", ev.Call.QualifiedName(), ev.News)
	case kcodex.ToolStarted:
		return fmt.Sprintf("tool %s started (%s)", madeBy(ev.Parent)+ev.Call.QualifiedName(), ev.Call.CallID)
	case kcodex.ToolDone:
		how := "done"
		if ev.Aborted {
			how = "aborted"
		}
		return fmt.Sprintf("tool %s %s (%s): %s", madeBy(ev.Parent)+ev.Call.QualifiedName(), how, ev.Call.CallID, clip(ev.Output))
	case kcodex.ApprovalResolved: // Lesson 110
		return fmt.Sprintf("call %s: %s by %s", ev.CallID, ev.Decision, ev.By)
	case kcodex.ToolRefused:
		return fmt.Sprintf("tool %s did not run (%s): %s", madeBy(ev.Parent)+ev.Call.QualifiedName(), ev.Call.CallID, clip(ev.Output))
	case kcodex.OutputCut: // Lesson 91
		return fmt.Sprintf("call %s: the model gets %d of %d tokens", ev.CallID, ev.Read, ev.Of)
	case kcodex.TurnDiff: // Lesson 57
		return fmt.Sprintf("the turn changed %v", ev.Files)
	case kcodex.PlanUpdate: // Lesson 58
		return fmt.Sprintf("plan: %d of %d steps done", ev.Done(), len(ev.Steps))
	case kcodex.QuestionsPosted: // Lesson 62
		return fmt.Sprintf("call %s asks, and does not wait: %d questions", ev.CallID, len(ev.Questions))
	case kcodex.Preempted:
		return fmt.Sprintf("request %d preempted, %d items kept", ev.N, ev.Kept)
	case kcodex.InputRecorded:
		return "input recorded: " + item(ev.Item)
	case kcodex.Retrying:
		return fmt.Sprintf("request %d failed (%v), try %d of %d in %v", ev.N, ev.Err, ev.Try, ev.Max, ev.Wait)
	case kcodex.RetryPreempted:
		return fmt.Sprintf("request %d: wait cut short", ev.N)
	}
	return fmt.Sprintf("%T", ev)
}

func item(it codexapi.Item) string {
	switch it.Type {
	case "message":
		var text strings.Builder
		for _, c := range it.Content {
			if c.Type == "input_image" { // Lesson 60
				c.Text = "[image]"
			}
			text.WriteString(c.Text)
		}
		who := it.Role
		if it.Phase != "" {
			who += "/" + it.Phase
		}
		return who + " " + clip(text.String())
	case "function_call":
		return fmt.Sprintf("function_call %s %s (%s)", it.QualifiedName(), it.Arguments, it.CallID)
	case "custom_tool_call": // Lesson 56
		return fmt.Sprintf("custom_tool_call %s %s (%s)", it.QualifiedName(), clip(it.Input), it.CallID)
	case "tool_search_call": // Lesson 65
		return fmt.Sprintf("tool_search_call %s (%s)", it.Arguments, it.CallID)
	case "web_search_call": // Lesson 63
		return "web_search_call " + clip(websearch.Describe(it))
	}
	return it.Type
}

func clip(s string) string {
	s = strings.ReplaceAll(s, "\n", "⏎")
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
