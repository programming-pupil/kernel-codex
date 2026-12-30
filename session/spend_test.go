package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
)

// noAccount is for a search with no session to pay for it.
func noAccount(spend.Entry) {}

func usageOf(input, cached, written, output int) *codexapi.Usage {
	u := &codexapi.Usage{InputTokens: input, OutputTokens: output, TotalTokens: input + output}
	u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens = cached, written
	return u
}

// replied is an answer that was billed u.
func replied(text string, u *codexapi.Usage) modeltest.Reply {
	r := modeltest.Answer(text)
	r.Events[len(r.Events)-1] = codexapi.Completed{ResponseID: "r", Usage: u, ServiceTier: "default"}
	return r
}

// startSpending starts a turn, and gives its id.
func startSpending(t *testing.T, s *Session, text string) string {
	t.Helper()
	r, err := s.StartTurn(t.Context(), text)
	if err != nil || r.TurnID == "" {
		t.Fatalf("StartTurn(%q): %+v, %v", text, r, err)
	}
	return r.TurnID
}

// spentIn is the events of Spent of a turn, and its end.
func spentIn(t *testing.T, s *Session, id string) []spend.Entry {
	t.Helper()
	var es []spend.Entry
	for {
		ev, err := s.NextEvent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		switch m := ev.Msg.(type) {
		case Spent:
			es = append(es, m.Entry)
			if got := s.Spent(); m.Session.Requests() > got.Requests() {
				t.Errorf("the event says %d requests, the session %d", m.Session.Requests(), got.Requests())
			}
		case TurnComplete, TurnAborted:
			if ev.ID == id {
				return es
			}
		}
	}
}

// TestSpentTurn: a turn whose first request is cut short: both are in the
// account, the one with the server's numbers, the other as one it said
// nothing of.
func TestSpentTurn(t *testing.T) {
	cut := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "r"}, codexapi.OutputTextDelta{Delta: "one two three"}}}
	c := config(modeltest.New(t, cut, replied("好", usageOf(3000, 1000, 1900, 50))))
	c.Engine.Retry = engine.Retry{Max: 1}
	s := Start(t.Context(), c)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	id := startSpending(t, s, "你好")
	es := spentIn(t, s, id)
	if len(es) != 2 {
		t.Fatalf("%d entries: %+v", len(es), es)
	}
	if e := es[0]; e.Unsaid != "cut off" || e.Counts != nil || e.Guess.Input <= 0 || e.Guess.Output != 3 || e.Turn != id || e.For != spend.Turn {
		t.Errorf("the first: %+v", e)
	}
	if e := es[1]; e.Counts == nil || *e.Counts != (spend.Counts{Input: 3000, Cached: 1000, Written: 1900, Output: 50}) || e.Tier != "default" || e.Model != "gpt-6-luna" {
		t.Errorf("the second: %+v", e)
	}
	a := s.Spent()
	if a.Requests() != 2 || a.Billed != 1 || a.Sum().Total() != 3050 {
		t.Errorf("account: %+v", a)
	}
}

// TestSpentCopies: an account handed out stays as it was when it was asked
// for, however much the session sends after that.
func TestSpentCopies(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t, replied("一", usageOf(100, 0, 0, 1)), replied("二", usageOf(200, 0, 0, 2)))))
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	spentIn(t, s, startSpending(t, s, "一"))
	all, here := s.Spent(), s.SpentHere()
	spentIn(t, s, startSpending(t, s, "二"))
	for name, a := range map[string]spend.Account{"Spent": all, "SpentHere": here} {
		if a.Sum().Input != 100 || a.Requests() != 1 {
			t.Errorf("%s, asked for after the first: %+v", name, a)
		}
	}
	if a := s.Spent(); a.Sum().Input != 300 || a.Requests() != 2 {
		t.Errorf("Spent, asked for after the second: %+v", a)
	}
}

// TestSpentHere: of a session resumed, what it had sent before is in Spent,
// and not in SpentHere.
func TestSpentHere(t *testing.T) {
	rec := newRollout(t, t.TempDir(), nil)
	c := config(modeltest.New(t, replied("一", usageOf(100, 0, 0, 1))))
	c.Rollout, c.ID = rec, "019b4a2e-0000-7000-8000-000000000038"
	s := Start(t.Context(), c)
	spentIn(t, s, startSpending(t, s, "一"))
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	c = config(modeltest.New(t, replied("二", usageOf(200, 0, 0, 2))))
	c.Restored = Restore(saved)
	s = Start(t.Context(), c)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	if a := s.SpentHere(); a.Requests() != 0 {
		t.Errorf("SpentHere, nothing sent yet: %+v", a)
	}
	spentIn(t, s, startSpending(t, s, "二"))
	if all, here := s.Spent(), s.SpentHere(); all.Sum().Input != 300 || here.Sum().Input != 200 || here.Requests() != 1 {
		t.Errorf("Spent %+v\nSpentHere %+v; want 300 tokens in, and 200", all, here)
	}
}

// TestSpentFile: the lines the file has of it, and that whoever resumes the
// session has the account whole.
func TestSpentFile(t *testing.T) {
	dir := t.TempDir()
	rec := newRollout(t, dir, nil)
	c := config(modeltest.New(t, replied("好", usageOf(3000, 0, 2900, 50)), modeltest.Answer("嗯"), replied("行", usageOf(3300, 2900, 300, 20))))
	c.Rollout, c.ID = rec, "019b4a2e-0000-7000-8000-000000000038"
	s := Start(t.Context(), c)
	for _, q := range []string{"一", "二", "三"} {
		spentIn(t, s, startSpending(t, s, q))
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.Lines(string(b)) {
		if strings.Contains(line, `"type":"token_`) {
			var l rollout.Line
			if err := json.Unmarshal([]byte(line), &l); err != nil {
				t.Fatal(err)
			}
			got = append(got, l.Type+" "+string(l.Payload))
		}
	}
	const thread = `{"thread_id":"019b4a2e-0000-7000-8000-000000000038","turn_id":"`
	want := []string{
		`token_usage_record ` + thread + `1","usage":{"input_tokens":3000,"cached_input_tokens":0,"cache_write_input_tokens":2900,"output_tokens":50,"reasoning_output_tokens":0,"total_tokens":3050},"purpose":"turn","model":"gpt-6-luna","service_tier":"default"}`,
		`event_msg {"type":"token_count","info":{"total_token_usage":{"input_tokens":3000,"cached_input_tokens":0,"cache_write_input_tokens":2900,"output_tokens":50,"reasoning_output_tokens":0,"total_tokens":3050},"last_token_usage":{"input_tokens":3000,"cached_input_tokens":0,"cache_write_input_tokens":2900,"output_tokens":50,"reasoning_output_tokens":0,"total_tokens":3050}}}`,
		`token_usage_record ` + thread + `2","usage":null,"purpose":"turn","model":"gpt-6-luna","unsaid":"not reported","guess":{`,
		`token_usage_record ` + thread + `3","usage":{"input_tokens":3300,`,
		`event_msg {"type":"token_count","info":{"total_token_usage":{"input_tokens":6300,"cached_input_tokens":2900,"cache_write_input_tokens":3200,"output_tokens":70,"reasoning_output_tokens":0,"total_tokens":6370},"last_token_usage":{"input_tokens":3300,`,
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("line %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	was, back := s.Spent(), Restore(saved).spent
	if back.Requests() != 3 || back.Billed != 2 || back.Sum() != was.Sum() || back.Guess != was.Guess {
		t.Errorf("read back: %+v\nwas        %+v", back, was)
	}
}

// TestSpentLeftBehind: a turn that does not stop in time is left behind, and
// what it does after is nobody's business, but for what it costs.
func TestSpentLeftBehind(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	s := Start(t.Context(), config(stubborn(func() { close(arrived); <-release })))
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	id := startSpending(t, s, "你好")
	<-arrived
	submit(t, s, Interrupt{})
	if es := spentIn(t, s, id); len(es) != 0 {
		t.Fatalf("booked before the turn was left behind: %+v", es)
	}
	close(release)
	ev, err := s.NextEvent(t.Context())
	if m, ok := ev.Msg.(Spent); err != nil || !ok || m.Entry.Unsaid != "stopped" || ev.ID != id {
		t.Errorf("%+v, %v; want the bill of the request it sent", ev, err)
	}
}

// stubborn is a model that does not heed ctx until f returns.
type stubborn func()

func (f stubborn) Stream(ctx context.Context, _ model.Prompt) (model.Stream, error) {
	f()
	return nil, ctx.Err()
}

// TestSpentSearchAndPicture: what the session asks for itself, beside the
// model. The one says nothing of what it cost; the other does, in tokens of
// its own.
func TestSpentSearchAndPicture(t *testing.T) {
	var es []spend.Entry
	book := func(e spend.Entry) { es = append(es, e) }
	search := &turnSearch{book: book}
	search.searched(t.Context(), nil)
	search.searched(t.Context(), &codexapi.APIError{StatusCode: 500}) // refused: nothing
	search.searched(t.Context(), errors.New("EOF"))
	stopped, stop := context.WithCancel(t.Context())
	stop()
	search.searched(stopped, context.Canceled)
	draw := &turnDrawing{book: book}
	req := codexapi.ImageRequest{Model: "gpt-image-2"}
	u := codexapi.ImageUsage{InputTokens: 500, OutputTokens: 450}
	u.InputTokensDetails.ImageTokens = 400
	draw.drew(t.Context(), req, &codexapi.ImageReply{Model: "gpt-image-2-2026", Usage: u}, nil)
	draw.drew(t.Context(), req, &codexapi.ImageReply{}, nil)
	draw.drew(t.Context(), req, nil, &codexapi.APIError{StatusCode: 504})
	draw.drew(t.Context(), req, nil, &codexapi.APIError{StatusCode: 400})
	var got []string
	for _, e := range es {
		got = append(got, string(e.For)+" "+e.Unsaid)
	}
	want := []string{"search not reported", "search cut off", "search stopped", "image ", "image not reported", "image cut off"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if e := es[3]; *e.Counts != (spend.Counts{Input: 500, Pictures: 400, Output: 450}) || e.Model != "gpt-image-2-2026" {
		t.Errorf("the picture: %+v %+v", e, e.Counts)
	}
}

// TestSpentWarmup: what is sent before the user says anything is paid for:
// it is in the account, of no turn, and in the file once there is one.
func TestSpentWarmup(t *testing.T) {
	m := &warming{Model: modeltest.New(t, replied("好", usageOf(3100, 3000, 90, 5))), used: usageOf(3000, 0, 2990, 0)}
	c := config(m)
	rec := newRollout(t, t.TempDir(), nil)
	c.Rollout, c.ID = rec, "019b4a2e-0000-7000-8000-000000000038"
	s := Start(t.Context(), c)
	submit(t, s, Prewarm{})
	for s.Spent().Requests() == 0 {
		time.Sleep(time.Millisecond)
	}
	es := spentIn(t, s, startSpending(t, s, "你好"))
	if len(es) != 2 || es[0].For != spend.Warmup || es[0].Turn != "" || es[0].Model != "gpt-6-luna" || es[0].Counts.Input != 3000 || es[1].For != spend.Turn {
		t.Errorf("%+v", es)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := Restore(saved).spent; got.Requests() != 2 || got.Sum() != (spend.Counts{Input: 6100, Cached: 3000, Written: 3080, Output: 5}) {
		t.Errorf("read back: %+v", got)
	}
}

// TestSpentWarmupStopped: one that was stopped, or failed, was sent all the
// same: about how much, is known.
func TestSpentWarmupStopped(t *testing.T) {
	gate := modeltest.NewGate()
	s := Start(t.Context(), config(&warming{Model: modeltest.New(t), gate: gate}))
	submit(t, s, Prewarm{})
	gate.Wait(t)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := s.Spent()
	if a.UnsaidCount() != 1 || a.Unsaid["stopped"] != 1 || a.Guess.Input <= 0 || a.Billed != 0 {
		t.Errorf("%+v", a)
	}
}
