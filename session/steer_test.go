package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 12: input that comes while a turn runs goes into that turn.

// upTo reads the events up to the last one of turn id, TurnComplete or
// TurnAborted, and returns them in one line each (describe).
func upTo(t *testing.T, s *Session, id string) []string {
	t.Helper()
	var got []string
	for {
		ev := next(t, s)
		got = append(got, describe(ev))
		switch ev.Msg.(type) {
		case TurnComplete, TurnAborted:
			if ev.ID == id {
				return got
			}
		}
	}
}

// items is every item of input in one line each (item).
func items(input []codexapi.Item) []string {
	var s []string
	for _, it := range input {
		s = append(s, item(it))
	}
	return s
}

// queued returns the events on the queue now, waiting for none.
func queued(s *Session) []Event {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var evs []Event
	for {
		ev, err := s.NextEvent(ctx)
		if err != nil {
			return evs
		}
		evs = append(evs, ev)
	}
}

func describeAll(evs []Event) []string {
	var s []string
	for _, ev := range evs {
		s = append(s, describe(ev))
	}
	return s
}

// arrived waits for g's next request.
func arrived(t *testing.T, g *gated, what string) {
	t.Helper()
	within(t, what, func() struct{} { return <-g.arrived })
}

// TestStartOrSteer: with no turn running, StartOrSteer starts one; with
// one running, it steers the input into it: the same turn, no second
// TurnStarted. The request in flight cannot carry it; the next one does,
// and InputRecorded comes right before it. One turn, one TurnComplete.
func TestStartOrSteer(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"session"}`)),
		modeltest.Answer("测试文件有 9 个。"),
	)
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	first, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。")
	if err != nil || first.TurnID != "1" || first.Steered || first.NotStarted != "" {
		t.Fatalf("StartOrSteer on an idle session = %+v, %v; want turn 1 started", first, err)
	}
	arrived(t, g, "request 1")
	second, err := s.StartOrSteer(t.Context(), "只要测试文件。")
	if err != nil || second.TurnID != "1" || !second.Steered || second.NotStarted != "" {
		t.Fatalf("StartOrSteer while turn 1 runs = %+v, %v; want steered into turn 1", second, err)
	}
	close(g.gate)
	got := upTo(t, s, "1")
	want := []string{
		"1 session.TurnStarted",
		"1 engine.RequestSent", "1 engine.ReplyReceived", "1 engine.ToolStarted", "1 engine.ToolDone",
		"1 engine.InputRecorded", "1 engine.RequestSent", "1 engine.ReplyReceived",
		"1 session.TurnComplete",
	}
	if !slices.Equal(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
	in := m.Prompts()[1].Input
	if last := item(in[len(in)-1]); last != "user 只要测试文件。" {
		t.Errorf("request 2 ends with %q, want what was steered in", last)
	}
}

// slowTool is how long the tool of TestSteerDuringTool runs.
const slowTool = 100 * time.Millisecond

// TestSteerDuringTool: input steered in while a tool runs goes into the
// next request after the call and its result, not between them: the turn
// records it itself, once the round is over. The tool runs for a while on
// its own, not until the test lets it go, so nothing orders the loop's
// work after the turn's: if the loop wrote the history itself, -race
// would see two writers.
func TestSteerDuringTool(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"session"}`)),
		modeltest.Answer("测试文件有 9 个。"),
	)
	cfg := config(m)
	cfg.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
		select {
		case <-time.After(slowTool):
		case <-ctx.Done():
		}
		return "found " + call.Arguments
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	for {
		if ev := next(t, s); describe(ev) == "1 engine.ToolStarted" {
			break
		}
	}
	r, err := s.StartOrSteer(t.Context(), "只要测试文件。")
	if err != nil || !r.Steered {
		t.Fatalf("StartOrSteer while the tool runs = %+v, %v; want steered", r, err)
	}
	complete(t, s, "1")
	in := m.Prompts()[1].Input
	got := items(in[len(in)-3:])
	want := []string{
		"function_call call_1",
		`function_call_output call_1 found {"q":"session"}`,
		"user 只要测试文件。",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the end of request 2:\n got %q\nwant %q", got, want)
	}
}

// TestSteerTwice: two things steered in go in as two user messages, in
// the order they came. The model had answered already: what waits makes
// one more request.
func TestSteerTwice(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"), modeltest.Answer("只有测试文件，9 个。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "request 1")
	for _, text := range []string{"只要测试文件。", "再说一共几个。"} {
		if r, err := s.StartOrSteer(t.Context(), text); err != nil || !r.Steered {
			t.Fatalf("StartOrSteer %q = %+v, %v; want steered", text, r, err)
		}
	}
	close(g.gate)
	if done := complete(t, s, "1"); done.Result.Requests != 2 {
		t.Errorf("Requests = %d, want 2", done.Result.Requests)
	}
	in := m.Prompts()[1].Input
	got := items(in[len(in)-3:])
	want := []string{"assistant 好的。", "user 只要测试文件。", "user 再说一共几个。"}
	if !slices.Equal(got, want) {
		t.Errorf("the end of request 2:\n got %q\nwant %q", got, want)
	}
}

// TestSteerEmpty: nothing to steer in. EmptyInput says which turn runs,
// and the turn sends no request for it.
func TestSteerEmpty(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "request 1")
	r, err := s.StartOrSteer(t.Context(), "")
	if err != nil || r.NotStarted != EmptyInput || r.Running != "1" || r.TurnID != "" || r.Steered {
		t.Errorf("StartOrSteer \"\" = %+v, %v; want EmptyInput, turn 1 running", r, err)
	}
	close(g.gate)
	if done := complete(t, s, "1"); done.Result.Requests != 1 {
		t.Errorf("Requests = %d, want 1", done.Result.Requests)
	}
}

// TestSteerWhileAdmitting: input steered in while the turn still waits for
// room goes out with the first request, after the question. Codex takes
// nothing before a turn's first request (can_drain_pending_input starts
// false when the turn has input); kcodex takes before every request, and
// saves one.
func TestSteerWhileAdmitting(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("只有测试文件，9 个。"))
	cfg := config(m)
	asked, letIn := make(chan struct{}), make(chan struct{})
	cfg.Admit = func(ctx context.Context, _ string) (func(), error) {
		close(asked)
		select {
		case <-letIn:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	within(t, "Admit", func() struct{} { return <-asked })
	if r, err := s.StartOrSteer(t.Context(), "只要测试文件。"); err != nil || !r.Steered {
		t.Fatalf("StartOrSteer while admitting = %+v, %v; want steered", r, err)
	}
	close(letIn)
	if done := complete(t, s, "1"); done.Result.Requests != 1 {
		t.Errorf("Requests = %d, want 1", done.Result.Requests)
	}
	got := items(m.Prompts()[0].Input)
	want := []string{"developer 回答只用一句话。", "user 列出 session 目录里的文件。", "user 只要测试文件。"}
	if !slices.Equal(got, want) {
		t.Errorf("request 1:\n got %q\nwant %q", got, want)
	}
}

// TestStartTurnBusy: StartTurn still starts a turn only on an idle
// session; busy, it says NotIdle, and which turn runs.
func TestStartTurnBusy(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "request 1")
	r, err := s.StartTurn(t.Context(), "只要测试文件。")
	if err != nil || r.NotStarted != NotIdle || r.Running != "1" || r.TurnID != "" || r.Steered {
		t.Errorf("StartTurn while turn 1 runs = %+v, %v; want NotIdle, turn 1 running", r, err)
	}
	close(g.gate)
	if done := complete(t, s, "1"); done.Result.Requests != 1 {
		t.Errorf("Requests = %d, want 1", done.Result.Requests)
	}
}

// TestSteerNoActiveTurn: Steer never starts a turn. On an idle session it
// says NoActiveTurn, and sends no event.
func TestSteerNoActiveTurn(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("好的。"))))
	next(t, s) // SessionConfigured
	r, err := s.Steer(t.Context(), "只要测试文件。", "1")
	if err != nil || r.NotStarted != NoActiveTurn || r.TurnID != "" || r.Running != "" {
		t.Errorf("Steer on an idle session = %+v, %v; want NoActiveTurn", r, err)
	}
	start, err := s.StartTurn(t.Context(), "列出 session 目录里的文件。")
	if err != nil || start.TurnID != "2" {
		t.Fatalf("StartTurn = %+v, %v; want turn 2", start, err)
	}
	if ev := next(t, s); describe(ev) != "2 session.TurnStarted" {
		t.Errorf("the event after Steer = %s, want turn 2's TurnStarted", describe(ev))
	}
	complete(t, s, "2")
}

// TestSteerExpectedTurn: the client steered into turn 1; turn 1 is over by
// now, and the next question runs as turn 3. More input for turn 1 must
// not land in turn 3: Steer says ExpectedTurnMismatch, and that turn 3
// runs. Steer into turn 3 goes in.
func TestSteerExpectedTurn(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Answer("session 目录里有 20 个文件。"), modeltest.Answer("测试文件有 9 个。"), // turn 1
		modeltest.Answer("engine 目录里有 8 个文件。"), // turn 3
	)
	g := gate(m)
	cfg := config(g)
	asked, letIn := make(chan struct{}), make(chan struct{})
	cfg.Admit = func(ctx context.Context, turnID string) (func(), error) {
		if turnID != "3" {
			return nil, nil
		}
		close(asked)
		select { // turn 3 waits for room, running all the same
		case <-letIn:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "turn 1's request 1")
	if r, err := s.Steer(t.Context(), "只要测试文件。", "1"); err != nil || r.TurnID != "1" || !r.Steered {
		t.Fatalf("Steer into turn 1 while it runs = %+v, %v; want steered", r, err)
	}
	close(g.gate)
	complete(t, s, "1")
	if r, err := s.StartTurn(t.Context(), "再列出 engine 目录。"); err != nil || r.TurnID != "3" {
		t.Fatalf("StartTurn = %+v, %v; want turn 3", r, err)
	}
	within(t, "turn 3's Admit", func() struct{} { return <-asked })

	late, err := s.Steer(t.Context(), "再说一共几个。", "1") // the client still thinks turn 1 runs
	if err != nil || late.NotStarted != ExpectedTurnMismatch || late.Running != "3" || late.TurnID != "" || late.Steered {
		t.Errorf("Steer into turn 1 = %+v, %v; want ExpectedTurnMismatch, turn 3 running", late, err)
	}
	if r, err := s.Steer(t.Context(), "只要 go 文件。", "3"); err != nil || r.TurnID != "3" || !r.Steered {
		t.Errorf("Steer into turn 3 = %+v, %v; want steered", r, err)
	}
	close(letIn)
	complete(t, s, "3")
	got := items(m.Prompts()[2].Input)
	want := []string{"user 再列出 engine 目录。", "user 只要 go 文件。"}
	if !slices.Equal(got[len(got)-2:], want) {
		t.Errorf("turn 3's request:\n got %q\nwant it to end with %q", got, want)
	}
	if slices.Contains(got, "user 再说一共几个。") {
		t.Errorf("turn 3's request carries what was meant for turn 1")
	}
}

// steerTask is a regular task the test drives. Its first run says it has
// started, waits for the test, and returns without a look at what was
// steered in, as if the engine took its last look just before; the run
// after that takes what waits, and hands it to the test.
type steerTask struct {
	started chan struct{}
	letGo   chan struct{}
	took    chan []codexapi.Item
}

func newSteerTask() steerTask {
	return steerTask{started: make(chan struct{}), letGo: make(chan struct{}), took: make(chan []codexapi.Item, 1)}
}

func (steerTask) kind() taskKind { return kindRegular }

func (st steerTask) run(_ context.Context, tc *turnContext, input string) (engine.Result, error) {
	if input != "" {
		close(st.started)
		<-st.letGo
		return engine.Result{Requests: 1, LastMessage: "第一段"}, nil
	}
	st.took <- tc.pending.take()
	return engine.Result{Requests: 1, LastMessage: "第二段"}, nil
}

// TestSteerContinuesTurn: input that comes after the engine's last look,
// before the turn's own: the turn's last look finds it, and the same turn
// goes on, in the same goroutine, holding its room. One TurnStarted, one
// TurnComplete; the requests of both runs add up.
func TestSteerContinuesTurn(t *testing.T) {
	st := newSteerTask()
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	if _, err := s.start(t.Context(), st, "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	within(t, "the first run", func() struct{} { return <-st.started })
	if r, err := s.StartOrSteer(t.Context(), "只要测试文件。"); err != nil || r.TurnID != "1" || !r.Steered {
		t.Fatalf("StartOrSteer = %+v, %v; want steered into turn 1", r, err)
	}
	close(st.letGo)
	took := within(t, "the second run", func() []codexapi.Item { return <-st.took })
	if got := items(took); !slices.Equal(got, []string{"user 只要测试文件。"}) {
		t.Errorf("the second run took %q, want what was steered in", got)
	}
	got := upTo(t, s, "1")
	if want := []string{"1 session.TurnStarted", "1 session.TurnComplete"}; !slices.Equal(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
}

// lastLookWindow returns an Admit whose release, for turn 1 only, says it
// has been called and waits for the test: it runs after the turn's last
// look, before its report, so the test can submit input right then.
func lastLookWindow(releasing, letGo chan struct{}) func(context.Context, string) (func(), error) {
	return func(_ context.Context, turnID string) (func(), error) {
		if turnID != "1" {
			return nil, nil
		}
		return func() {
			close(releasing)
			<-letGo
		}, nil
	}
}

// reachLoop is how long the test gives a submission to reach the loop.
const reachLoop = 50 * time.Millisecond

// TestSteerAfterLastLook: input that comes after the turn's last look,
// while it lets go of its room. The buffer is closed, so it cannot go in;
// the loop waits for the turn's report, closes its books, and then takes
// the input as on an idle session: StartOrSteer starts a new turn, which
// carries it; Steer says NoActiveTurn. Either way TurnComplete of turn 1
// comes first, before the answer.
func TestSteerAfterLastLook(t *testing.T) {
	for _, steer := range []string{"StartOrSteer", "Steer"} {
		t.Run(steer, func(t *testing.T) {
			m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好的。") })
			cfg := config(m)
			releasing, letGo := make(chan struct{}), make(chan struct{})
			cfg.Admit = lastLookWindow(releasing, letGo)
			s := Start(t.Context(), cfg)
			next(t, s) // SessionConfigured
			if _, err := s.StartTurn(t.Context(), "列出 session 目录里的文件。"); err != nil {
				t.Fatal(err)
			}
			within(t, "turn 1's release", func() struct{} { return <-releasing })
			queued(s) // turn 1's events so far: all out before its release
			reply := make(chan TurnStart, 1)
			go func() {
				var r TurnStart
				if steer == "Steer" {
					r, _ = s.Steer(t.Context(), "再补一句。", "1")
				} else {
					r, _ = s.StartOrSteer(t.Context(), "再补一句。")
				}
				reply <- r
			}()
			time.Sleep(reachLoop)
			close(letGo)
			r := within(t, steer, func() TurnStart { return <-reply })
			out := queued(s) // what was out when the answer came
			if len(out) < 1 || describe(out[0]) != "1 session.TurnComplete" {
				t.Errorf("out when the answer came: %q; want turn 1's TurnComplete first", describeAll(out))
				if !slices.Contains(describeAll(out), "1 session.TurnComplete") {
					complete(t, s, "1")
				}
			} else if done := out[0].Msg.(TurnComplete); done.Result.Requests != 1 {
				t.Errorf("turn 1: Requests = %d, want 1", done.Result.Requests)
			}
			if steer == "Steer" {
				if r.NotStarted != NoActiveTurn || r.Steered {
					t.Errorf("Steer into turn 1 = %+v, want NoActiveTurn", r)
				}
				return
			}
			if r.TurnID != "2" || r.Steered {
				t.Errorf("StartOrSteer = %+v, want turn 2 started", r)
				for _, p := range m.Prompts() {
					if slices.Contains(items(p.Input), "user 再补一句。") {
						return
					}
				}
				t.Fatalf("no request carries what came in: turn 1 never saw it, and no turn started for it")
			}
			if len(out) < 2 || describe(out[1]) != "2 session.TurnStarted" {
				t.Errorf("out when the answer came: %q; want turn 2's TurnStarted after turn 1's TurnComplete", describeAll(out))
			}
			if !slices.Contains(describeAll(out), "2 session.TurnComplete") {
				complete(t, s, "2")
			}
			if got := items(m.Prompts()[1].Input); got[len(got)-1] != "user 再补一句。" {
				t.Errorf("turn 2's request 1 ends with %q, want what came in", got[len(got)-1])
			}
		})
	}
}

// errServer is how the model fails in TestSteerLeftAfterError.
var errServer = errors.New("HTTP 500 server_error: The server had an error while processing your request")

// TestSteerLeftAfterError: the turn fails before the request that would
// carry what was steered in. It goes into the history as the turn closes,
// with InputRecorded before TurnComplete; the next turn's model reads it.
func TestSteerLeftAfterError(t *testing.T) {
	m := modeltest.New(t, modeltest.Fail(errServer), modeltest.Answer("只有测试文件，9 个。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "request 1")
	if r, err := s.StartOrSteer(t.Context(), "只要测试文件。"); err != nil || !r.Steered {
		t.Fatalf("StartOrSteer = %+v, %v; want steered", r, err)
	}
	close(g.gate)
	got := upTo(t, s, "1")
	want := []string{"1 session.TurnStarted", "1 engine.RequestSent", "1 engine.InputRecorded", "1 session.TurnComplete"}
	if !slices.Equal(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
	if last := record(s, 1); last != "只要测试文件。" {
		t.Errorf("the history ends with %q, want what was steered in", last)
	}
	if _, err := s.StartTurn(t.Context(), "再试一次。"); err != nil {
		t.Fatal(err)
	}
	complete(t, s, "3")
	in := items(m.Prompts()[1].Input)
	if want := []string{"user 只要测试文件。", "user 再试一次。"}; !slices.Equal(in[len(in)-2:], want) {
		t.Errorf("the next turn's request:\n got %q\nwant it to end with %q", in, want)
	}
}

// TestSteerInterrupted: the user stops the turn before the request that
// would carry what was steered in. It is dropped: the history ends with
// the marker, and the next turn's request does not carry it.
func TestSteerInterrupted(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteer(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "request 1")
	if r, err := s.StartOrSteer(t.Context(), "只要测试文件。"); err != nil || !r.Steered {
		t.Fatalf("StartOrSteer = %+v, %v; want steered", r, err)
	}
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	if last := record(s, 1); last != turnAbortedMarker {
		t.Errorf("the history ends with %q, want the marker", last)
	}
	close(g.gate)
	if _, err := s.StartTurn(t.Context(), "再列一次。"); err != nil {
		t.Fatal(err)
	}
	complete(t, s, "4")
	if in := items(m.Prompts()[0].Input); slices.Contains(in, "user 只要测试文件。") {
		t.Errorf("the next turn's request carries what was steered into the turn stopped:\n%q", in)
	}
}

// TestSteerUserShell: a user shell command's turn takes input too. It asks
// no model, so what was steered in goes into the history as the turn
// closes, after the command's record; the next turn's model reads it.
func TestSteerUserShell(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	id := shell(t, s, "sleep 0.3")
	for {
		if ev := next(t, s); describe(ev) == id+" session.ShellStarted" {
			break
		}
	}
	r, err := s.StartOrSteer(t.Context(), "跑完告诉我结果。")
	if err != nil || r.TurnID != id || !r.Steered {
		t.Fatalf("StartOrSteer while the command runs = %+v, %v; want steered into turn %s", r, err, id)
	}
	got := upTo(t, s, id)
	want := []string{id + " session.ShellDone", id + " engine.InputRecorded", id + " session.TurnComplete"}
	if !slices.Equal(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
	if prev := record(s, 2); !strings.HasPrefix(prev, "<user_shell_command>") {
		t.Errorf("the item before the last = %q, want the command's record", prev)
	}
	if last := record(s, 1); last != "跑完告诉我结果。" {
		t.Errorf("the history ends with %q, want what was steered in", last)
	}
}
