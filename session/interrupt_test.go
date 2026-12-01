package session

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// aborted reads events up to the TurnAborted of turn id, and returns it.
// A TurnComplete of turn id fails the test: a turn ends with one or the
// other.
func aborted(t *testing.T, s *Session, id string) TurnAborted {
	t.Helper()
	for {
		ev := next(t, s)
		if ev.ID != id {
			continue
		}
		switch m := ev.Msg.(type) {
		case TurnAborted:
			return m
		case TurnComplete:
			t.Fatalf("turn %s: TurnComplete, error %v; want TurnAborted", id, m.Err)
		}
	}
}

// record is the text of the item back from the end of the history: 1 is
// the last. Call it only when no turn is running.
func record(s *Session, back int) string {
	items := s.history.ForPrompt()
	return items[len(items)-back].Content[0].Text
}

// lingering is gated, and slow to let go: once a request's context ends,
// it takes 20ms more to return, as a connection takes a moment to close.
type lingering struct{ *gated }

func (l lingering) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s, err := l.gated.Stream(ctx, p)
	if ctx.Err() != nil {
		time.Sleep(20 * time.Millisecond)
	}
	return s, err
}

// TestInterrupt: Interrupt stops the turn running, and only the turn. Its
// last event is TurnAborted, not TurnComplete; the session goes on, and
// the next turn's request carries what the stopped one left, the
// question.
func TestInterrupt(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived // the model is thinking
	id, err := s.Submit(t.Context(), Interrupt{})
	if err != nil || id != "2" {
		t.Fatalf("Submit(Interrupt) = %q, %v; want id 2", id, err)
	}
	want := []string{"1 session.TurnStarted", "1 engine.RequestSent", "1 session.TurnAborted"}
	var last Event
	for i, w := range want {
		last = next(t, s)
		if got := describe(last); got != w {
			t.Fatalf("event %d = %s, want %s", i, got, w)
		}
	}
	if r := last.Msg.(TurnAborted).Reason; r != Interrupted {
		t.Errorf("TurnAborted.Reason = %q, want %q", r, Interrupted)
	}
	close(g.gate)
	start, err := s.StartTurn(t.Context(), "换个问题")
	if err != nil || start.TurnID != "3" {
		t.Fatalf("StartTurn after Interrupt = %+v, %v; want turn 3", start, err)
	}
	for {
		ev := next(t, s)
		if ev.ID != "3" {
			t.Fatalf("after TurnAborted: %s, want only turn 3's events", describe(ev))
		}
		if done, ok := ev.Msg.(TurnComplete); ok {
			if done.Err != nil {
				t.Errorf("turn 3 failed: %v", done.Err)
			}
			break
		}
	}
	in := m.Prompts()[0].Input
	if got := in[1].Content[0].Text; got != "想想" {
		t.Errorf("item 1 of turn 3's request = %q, want the question stopped", got)
	}
	if got := in[len(in)-1].Content[0].Text; got != "换个问题" {
		t.Errorf("last item of turn 3's request = %q, want its question", got)
	}
}

// TestInterruptThenStart: a StartTurn submitted right after Interrupt
// starts a turn, though the turn stopped takes a moment to let go: the
// loop takes the StartTurn only once that turn has stopped.
func TestInterruptThenStart(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好的。")))
	s := Start(t.Context(), config(lingering{g}))
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	start, err := s.StartTurn(t.Context(), "换个问题")
	if err != nil || start.TurnID != "3" {
		t.Fatalf("StartTurn right after Interrupt = %+v, %v; want turn 3", start, err)
	}
	close(g.gate)
	if done := complete(t, s, "3"); done.Err != nil {
		t.Errorf("turn 3 failed: %v", done.Err)
	}
}

// TestInterruptIdle: with no turn running, Interrupt does nothing, and
// sends no event: the next event is the next turn's TurnStarted. Before
// any turn, and right after one.
func TestInterruptIdle(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))))
	next(t, s) // SessionConfigured
	for _, q := range []string{"第一个问题", "第二个问题"} {
		id, err := s.Submit(t.Context(), Interrupt{})
		if err != nil {
			t.Fatal(err)
		}
		start, err := s.StartTurn(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := describe(next(t, s)), start.TurnID+" session.TurnStarted"; got != want {
			t.Errorf("first event after Interrupt %s = %s, want %s", id, got, want)
		}
		complete(t, s, start.TurnID) // over before the next Interrupt
	}
}

// TestInterruptUserShell: Interrupt stops a user shell command at once,
// and only the command: ShellDone says it was aborted, TurnAborted ends
// its turn, and the next command runs.
func TestInterruptUserShell(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	id := shell(t, s, "sleep 30")
	next(t, s) // TurnStarted
	next(t, s) // ShellStarted
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	ev := next(t, s)
	if d, ok := ev.Msg.(ShellDone); !ok || ev.ID != id || d.ExitCode != -1 || d.Output != "command aborted by user" {
		t.Errorf("after Interrupt = %s %+v, want ShellDone, exit -1, command aborted by user", describe(ev), ev.Msg)
	}
	if got := describe(next(t, s)); got != id+" session.TurnAborted" {
		t.Errorf("then %s, want TurnAborted", got)
	}
	again := shell(t, s, "echo 还在")
	for {
		ev := next(t, s)
		if d, ok := ev.Msg.(ShellDone); ok && ev.ID == again {
			if d.ExitCode != 0 || d.Output != "还在\n" {
				t.Errorf("the next command: %+v", d)
			}
			break
		}
	}
}

// stubbornTask is a task that does not heed ctx: a tool stuck in a system
// call, a model that never looks at ctx. Let go, it does what a task left
// behind would: it reads the history, writes it, reports, and returns.
type stubbornTask struct {
	first   []codexapi.Item // recorded the moment it runs
	running chan struct{}   // closed once it runs
	write   chan struct{}   // it waits for this, whatever ctx says
	wrote   chan struct{}   // closed once it has read, written and reported
	finish  chan struct{}   // then it waits for this to return
}

// newStubborn returns a stubbornTask; whatever the test has not let go of
// by its end, it lets go then, so the task's goroutine is over.
func newStubborn(t *testing.T) stubbornTask {
	st := stubbornTask{nil, make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})}
	t.Cleanup(func() { letGo(st.write); letGo(st.finish) })
	return st
}

// letGo closes c, unless it is closed already. Only the test's goroutine
// closes the stubbornTask's channels.
func letGo(c chan struct{}) {
	select {
	case <-c:
	default:
		close(c)
	}
}

func (stubbornTask) kind() taskKind { return "stubborn" }

func (st stubbornTask) run(_ context.Context, tc *turnContext, _ string) (engine.Result, error) {
	tc.history.Record(st.first...)
	close(st.running)
	<-st.write
	_ = tc.history.ForPrompt() // what a model asked now would be sent
	tc.history.Record(codexapi.UserMessage("迟到的记录"))
	tc.emit(Noted{"迟到的事件"})
	close(st.wrote)
	<-st.finish
	return engine.Result{}, nil
}

// TestInterruptStubbornTask: a task that does not heed ctx. Interrupt
// waits 100ms for it, then leaves it behind: TurnAborted is out, and the
// next turn starts. Let go, the task left behind reads and writes the
// history and reports while the next turn runs, and returns: none of it
// gets through, and its late report does not end the next turn.
func TestInterruptStubbornTask(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好的。")))
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	st := newStubborn(t)
	if _, err := s.start(t.Context(), st, ""); err != nil { // turn 1
		t.Fatal(err)
	}
	<-st.running
	begin := time.Now()
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	if took := time.Since(begin); took < interruptGrace || took > time.Second {
		t.Errorf("TurnAborted after %v, want the grace, %v, and a little more", took, interruptGrace)
	}
	// The slot is free at once; the task left behind goes on as the next
	// turn starts.
	letGo(st.write)
	start, err := s.StartTurn(t.Context(), "新的问题")
	if err != nil || start.TurnID != "3" {
		t.Fatalf("StartTurn after TurnAborted = %+v, %v; want turn 3", start, err)
	}
	<-g.arrived // turn 3 waits for the model
	for ev := next(t, s); describe(ev) != "3 engine.RequestSent"; ev = next(t, s) {
		if ev.ID != "3" {
			t.Errorf("after TurnAborted: %s", describe(ev))
		}
	}
	<-st.wrote
	letGo(st.finish) // it returns, and reports
	// The loop has nothing else to do: what the late report does, if
	// anything, shows now.
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if ev, err := s.NextEvent(ctx); err == nil {
		t.Errorf("while turn 3 waits for the model: %s, want no event", describe(ev))
	}
	if r, err := s.StartTurn(t.Context(), "再来"); err != nil || r.NotStarted != NotIdle {
		t.Errorf("StartTurn while turn 3 runs = %+v, %v; want NotIdle", r, err)
	}
	close(g.gate)
	for {
		ev := next(t, s)
		if ev.ID == "1" {
			t.Errorf("after TurnAborted: %s", describe(ev))
		}
		if done, ok := ev.Msg.(TurnComplete); ok && ev.ID == "3" {
			if done.Err != nil {
				t.Errorf("turn 3 failed: %v", done.Err)
			}
			break
		}
	}
	for _, it := range s.history.ForPrompt() {
		if it.Type == "message" && it.Content[0].Text == "迟到的记录" {
			t.Error("the history holds what the turn left behind wrote")
		}
	}
}

// item is an item in one line: its kind, and its text, output or call_id.
func item(it codexapi.Item) string {
	switch it.Type {
	case "message":
		return it.Role + " " + it.Content[0].Text
	case "function_call":
		return "function_call " + it.CallID
	case "function_call_output":
		return "function_call_output " + it.CallID + " " + it.Output
	}
	return it.Type
}

// TestInterruptMarker: once a turn is stopped, the history gets a marker,
// a user message in Codex's words, after all the turn wrote: the next
// request carries the question stopped, the marker, the next question.
func TestInterruptMarker(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	close(g.gate)
	start, err := s.StartTurn(t.Context(), "第二个问题")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, start.TurnID)
	want := []string{
		"developer 回答只用一句话。",
		"user 想想",
		"user <turn_aborted>\nThe user interrupted the previous turn on purpose. If any tools/commands were aborted, they may have partially executed.\n</turn_aborted>",
		"user 第二个问题",
	}
	in := m.Prompts()[0].Input
	if len(in) != len(want) {
		t.Fatalf("the next request has %d items, want %d", len(in), len(want))
	}
	for i, w := range want {
		if got := item(in[i]); got != w {
			t.Errorf("item %d = %q, want %q", i, got, w)
		}
	}
}

// stopMidTool runs a turn whose model calls three tools, stops it while
// the second runs, a tool that does not heed ctx, then asks one more
// question. It returns the model: its second prompt is that question's
// request.
func stopMidTool(t *testing.T) *modeltest.Model {
	t.Helper()
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`), modeltest.Call("call_2", "lookup", `{"q":"b"}`),
			modeltest.Call("call_3", "lookup", `{"q":"c"}`)),
		modeltest.Answer("好的。"),
	)
	cfg := config(m)
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	cfg.Engine.RunTool = func(_ context.Context, call codexapi.Item) string {
		if call.CallID == "call_2" {
			<-stuck // it does not heed ctx
		}
		return "found " + call.Arguments
	}
	s := Start(t.Context(), cfg)
	if _, err := s.StartTurn(t.Context(), "查三样东西"); err != nil {
		t.Fatal(err)
	}
	for {
		ev := next(t, s)
		if e, ok := ev.Msg.(TurnEvent); ok {
			if st, ok := e.Event.(engine.ToolStarted); ok && st.Call.CallID == "call_2" {
				break
			}
		}
	}
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	start, err := s.StartTurn(t.Context(), "算了，换个问题")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, start.TurnID)
	return m
}

// TestInterruptMidToolHistory: a turn stopped on the second of three
// calls, whose tool does not heed ctx. The next request carries the three
// calls, each with its result, in the order the engine recorded them,
// then the marker: the results come before it, though the tool is still
// running.
func TestInterruptMidToolHistory(t *testing.T) {
	m := stopMidTool(t)
	want := []string{
		"developer 回答只用一句话。",
		"user 查三样东西",
		"function_call call_1",
		"function_call call_2",
		"function_call call_3",
		`function_call_output call_1 found {"q":"a"}`,
		`function_call_output call_2 aborted by user after [0-9]+\.[0-9]s`,
		"function_call_output call_3 aborted before dispatch",
		"user <turn_aborted>\n.*",
		"user 算了，换个问题",
	}
	in := m.Prompts()[1].Input
	if len(in) != len(want) {
		t.Fatalf("the next request has %d items, want %d: %q", len(in), len(want), in)
	}
	for i, w := range want {
		if got := item(in[i]); !regexp.MustCompile("(?s)^" + w + "$").MatchString(got) {
			t.Errorf("item %d = %q, want %q", i, got, w)
		}
	}
}

// TestInterruptRepairsCalls: a task records a call, then gets stuck,
// heeding no ctx, before it records the result; it is left behind. The
// call gets "aborted" for a result, before the marker, and the next
// request goes through: the API would refuse a call without its result.
func TestInterruptRepairsCalls(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	s := Start(t.Context(), config(m))
	st := newStubborn(t)
	st.first = []codexapi.Item{modeltest.Call("call_1", "lookup", `{"q":"a"}`)}
	if _, err := s.start(t.Context(), st, ""); err != nil {
		t.Fatal(err)
	}
	<-st.running
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	var got []string
	for _, it := range s.history.ForPrompt() {
		got = append(got, item(it))
	}
	want := []string{"developer 回答只用一句话。", "function_call call_1", "function_call_output call_1 aborted"}
	if len(got) != 4 || fmt.Sprint(got[:3]) != fmt.Sprint(want) || got[3] != "user "+turnAbortedMarker {
		t.Errorf("history = %q, want %q and the marker", got, want)
	}
	start, err := s.StartTurn(t.Context(), "接着说")
	if err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, start.TurnID); done.Err != nil {
		t.Errorf("the next turn: %v", done.Err)
	}
}

// TestShutdownStubbornTask: Shutdown stops a task that does not heed ctx
// the way Interrupt does: it waits 100ms, then leaves it behind; then
// TurnAborted, and ShutdownComplete. Let go, the task left behind writes
// and reports into a session that is over: nothing comes of it.
func TestShutdownStubbornTask(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	st := newStubborn(t)
	if _, err := s.start(t.Context(), st, ""); err != nil {
		t.Fatal(err)
	}
	<-st.running
	begin := time.Now()
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begin); took < interruptGrace {
		t.Errorf("ShutdownAndWait took %v, want the grace, %v, at least", took, interruptGrace)
	}
	for _, w := range []string{"1 session.TurnStarted", "1 session.TurnAborted", "2 session.ShutdownComplete"} {
		if got := describe(next(t, s)); got != w {
			t.Errorf("event %s, want %s", got, w)
		}
	}
	letGo(st.write)
	<-st.wrote
	letGo(st.finish)
	if ev, err := s.NextEvent(t.Context()); !errors.Is(err, ErrClosed) {
		t.Errorf("after ShutdownComplete: %s, %v; want ErrClosed", describe(ev), err)
	}
}
