package session

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// resume reads the file at path back, and starts a session that goes on
// from it with cfg, writing on at its end. Lesson 39.
func resume(t *testing.T, path string, cfg Config) (*Session, *Restored) {
	t.Helper()
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r := Restore(saved)
	rec, err := rollout.Resume(saved, rollout.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Restored, cfg.Rollout = r, rec
	return Start(t.Context(), cfg), r
}

// describeItems is items, one line each: "message user 查一下",
// "function_call call_1", "function_call_output call_1 aborted", ...
func describeItems(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		s := it.Type
		switch {
		case it.Role != "":
			s += " " + it.Role + " " + it.Content[0].Text
		case it.Type == "function_call_output":
			s += " " + it.CallID + " " + it.Output
		case it.CallID != "":
			s += " " + it.CallID
		}
		out = append(out, s)
	}
	return out
}

// runTurn runs one turn of s, with input, to its end.
func runTurn(t *testing.T, s *Session, input string) (string, TurnComplete) {
	t.Helper()
	start, err := s.StartTurn(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	return start.TurnID, complete(t, s, start.TurnID)
}

// TestRestore: a session that ended is resumed. The next request sends
// the whole conversation, then the new input, the instructions once; the
// next turn is "2", and its lines go on at the end of the same file,
// after the settings it goes on with.
func TestRestore(t *testing.T) {
	m := modeltest.New(t,
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 120),
		withUsage(modeltest.Answer("找到了。"), 150),
	)
	cfg := config(m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	runTurn(t, s, "查一下")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := cfg.Rollout.Path()
	before := describeLines(readRollout(t, path))

	m2 := modeltest.New(t, withUsage(modeltest.Answer("还是那个。"), 170))
	s2, r := resume(t, path, config(m2))
	if s2.ID() != rollout.IDFromPath(path) || r.ID() != s2.ID() {
		t.Errorf("ID %q: not the file's", s2.ID())
	}
	id, done := runTurn(t, s2, "再查一次")
	if done.Err != nil || id != "2" {
		t.Fatalf("turn %q: %v; want turn 2, done", id, done.Err)
	}
	if err := s2.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"message developer 回答只用一句话。",
		"message user 查一下",
		"function_call call_1",
		"function_call_output call_1 found {\"q\":\"a\"}",
		"message assistant 找到了。",
		"message user 再查一次",
	}
	if got := describeItems(m2.Prompts()[0].Input); !slices.Equal(got, want) {
		t.Errorf("request after the resume:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	wantFile := append(before,
		"event_msg thread_settings_applied", // what it goes on with: none was written
		"event_msg task_started 2",
		"turn_context gpt-6-luna",
		"response_item message user 再查一次",
		"response_item message assistant 还是那个。",
		"event_msg token_count 170",
		"event_msg task_complete 2",
	)
	if got := describeLines(readRollout(t, path)); !slices.Equal(got, wantFile) {
		t.Errorf("file:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantFile, "\n"))
	}
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range saved.Lines {
		if l.Ordinal != uint64(i) {
			t.Fatalf("line %d is numbered %d", i, l.Ordinal)
		}
	}
}

// TestRestoreLastTurn: what the session knows of its last turn comes
// back, for the next turn on another model to check (Lesson 35): the
// model, the usage of the last reply, and how much history it counted.
func TestRestoreLastTurn(t *testing.T) {
	m := modeltest.New(t,
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 120),
		withUsage(modeltest.Answer("找到了。"), 150),
	)
	cfg := config(m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	runTurn(t, s, "查一下")
	before := s.last // read once the turn is over: no one writes it now
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(cfg.Rollout.Path())
	if err != nil {
		t.Fatal(err)
	}
	r := Restore(saved)
	if r.last != before || r.Model() != "gpt-6-luna" || r.turns != 1 {
		t.Errorf("restored %+v, turns %d; want %+v, 1", r.last, r.turns, before)
	}
}

// TestRestoreUnanswered: the process died while a tool ran. Its file
// ends with the call, no output: the next request answers it "aborted",
// right after it, or the API would refuse it. The file is left as it is:
// no tool said "aborted".
func TestRestoreUnanswered(t *testing.T) {
	m := modeltest.New(t,
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 120),
		withUsage(modeltest.Answer("找到了。"), 150),
	)
	cfg := config(m)
	running, release := make(chan struct{}), make(chan struct{})
	cfg.Engine.RunTool = func(ctx context.Context, _ codexapi.Item) string {
		close(running)
		<-release
		return "found"
	}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	start, err := s.StartTurn(t.Context(), "查一下")
	if err != nil {
		t.Fatal(err)
	}
	within(t, "the tool to start", func() any { <-running; return nil })
	// What a kill -9 now would leave: the file as it is, copied away.
	b, err := os.ReadFile(cfg.Rollout.Path())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), filepath.Base(cfg.Rollout.Path()))
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	close(release)
	complete(t, s, start.TurnID)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	m2 := modeltest.New(t, modeltest.Answer("刚才没查完。"))
	s2, r := resume(t, path, config(m2))
	if got := r.Aborted(); !slices.Equal(got, []string{"call_1"}) {
		t.Errorf("Aborted() = %q, want call_1", got)
	}
	if _, done := runTurn(t, s2, "接着来"); done.Err != nil {
		t.Fatalf("turn after the resume: %v", done.Err)
	}
	if err := s2.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"message developer 回答只用一句话。",
		"message user 查一下",
		"function_call call_1",
		"function_call_output call_1 aborted",
		"message user 接着来",
	}
	if got := describeItems(m2.Prompts()[0].Input); !slices.Equal(got, want) {
		t.Errorf("request after the resume:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, l := range describeLines(readRollout(t, path)) {
		if strings.HasPrefix(l, "response_item function_call_output") {
			t.Errorf("the file has %q: the answer is for the model only", l)
		}
	}
	// The reply counted the call, not the answer after it: the answer is
	// what the next turn's estimate starts from.
	if r.last.tokens != 120 || r.last.items != 4 {
		t.Errorf("last turn %+v: want 120 tokens, 4 items", r.last)
	}
}

// TestRestoreWarns: the first turn after a resume on another model starts
// with a warning, in Codex's words; the turns after it do not, nor does a
// turn on the same model.
func TestRestoreWarns(t *testing.T) {
	cfg := config(modeltest.New(t, modeltest.Answer("好。")))
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	runTurn(t, s, "你好")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	warnings := func(s *Session, input string) []string {
		start, err := s.StartTurn(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for {
			ev := next(t, s)
			if w, ok := ev.Msg.(TurnEvent); ok {
				if w, ok := w.Event.(engine.Warning); ok && ev.ID == start.TurnID {
					out = append(out, w.Message)
				}
			}
			if _, ok := ev.Msg.(TurnComplete); ok && ev.ID == start.TurnID {
				return out
			}
		}
	}

	other := config(modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。")))
	other.Engine.ModelName = "gpt-6.2-sol"
	s2, _ := resume(t, cfg.Rollout.Path(), other)
	want := "This session was recorded with model `gpt-6-luna` but is resuming with `gpt-6.2-sol`. " +
		"Consider switching back to `gpt-6-luna` as it may affect kcodex performance."
	if got := warnings(s2, "还在吗"); !slices.Equal(got, []string{want}) {
		t.Errorf("first turn warns %q, want %q", got, want)
	}
	if got := warnings(s2, "在吗"); got != nil {
		t.Errorf("second turn warns %q", got)
	}
	if err := s2.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	same := config(modeltest.New(t, modeltest.Answer("好。")))
	same.Engine.ModelName = "gpt-6.2-sol" // the last turn's now
	s3, _ := resume(t, cfg.Rollout.Path(), same)
	if got := warnings(s3, "还在吗"); got != nil {
		t.Errorf("the model of the last turn written: warns %q", got)
	}
	if err := s3.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestRestoreSettings: a resume writes the settings it goes on with, if
// they are not the last ones written, even with no turn after it; the
// same ones are not written again.
func TestRestoreSettings(t *testing.T) {
	cfg := config(modeltest.New(t, modeltest.Answer("好。")))
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	runTurn(t, s, "你好")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := cfg.Rollout.Path()
	count := func() int {
		n := 0
		for _, l := range readRollout(t, path) {
			if l.Payload.Type == "thread_settings_applied" {
				n++
			}
		}
		return n
	}
	for i, want := range []int{1, 1} { // none written yet, then the same ones
		s, r := resume(t, path, config(modeltest.New(t)))
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := count(); got != want {
			t.Errorf("resume %d: %d thread_settings_applied, want %d", i+1, got, want)
		}
		if i == 1 {
			if st, ok := r.Settings(); !ok || st != s.Settings() {
				t.Errorf("Settings() = %+v, %v; want %+v", st, ok, s.Settings())
			}
		}
	}
	changed := config(modeltest.New(t))
	changed.Engine.ModelName = "gpt-6.2-sol"
	s3, _ := resume(t, path, changed)
	if err := s3.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 2 {
		t.Errorf("another model: %d thread_settings_applied, want 2", got)
	}
}

// TestRestoreSkips: a line whose payload is not what its type says is
// skipped and counted; the rest come back.
func TestRestoreSkips(t *testing.T) {
	saved := &rollout.Saved{Meta: rollout.SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000039"}, Lines: []rollout.Line{
		{Type: rollout.ResponseItemLine, Payload: []byte(`{"type":"message","role":"user","content":[{"type":"input_text","text":"你好"}]}`)},
		{Type: rollout.ResponseItemLine, Payload: []byte(`{"role":"user"}`)},                      // no type
		{Type: rollout.ResponseItemLine, Payload: []byte(`{"type":7}`)},                           // a type that is no string
		{Type: rollout.TurnContextLine, Payload: []byte(`{"turn_id":3}`)},                         // an id that is no string
		{Type: rollout.EventMsgLine, Payload: []byte(`{"type":"task_started","turn_id":"019b"}`)}, // Codex's: no number
		{Type: rollout.EventMsgLine, Payload: []byte(`{"type":"task_started","turn_id":"7"}`)},
	}}
	r := Restore(saved)
	if r.Skipped() != 3 || len(r.items) != 1 || r.turns != 7 {
		t.Errorf("skipped %d, %d items, turns %d; want 3, 1, 7", r.Skipped(), len(r.items), r.turns)
	}
}
