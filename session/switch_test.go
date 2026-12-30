package session

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 35: the model changes between turns; the history the old one
// built stays as it is.

// using is r with its usage: total tokens, as the server counts what the
// request held and what the reply wrote.
func using(r modeltest.Reply, total int) modeltest.Reply {
	return r.Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{TotalTokens: total} })
}

// switchTo changes the model, failing the test if it is refused.
func switchTo(t *testing.T, s *Session, model string) {
	t.Helper()
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value(model)}); err != nil {
		t.Fatal(err)
	}
}

// turn starts a turn and returns how it ended.
func turn(t *testing.T, s *Session, text string) TurnComplete {
	t.Helper()
	r, err := s.StartTurn(t.Context(), text)
	if err != nil {
		t.Fatalf("StartTurn(%q): %v", text, err)
	}
	return complete(t, s, r.TurnID)
}

// TestSwitchTooLarge: the conversation holds 300,000 tokens on
// gpt-6.1-sol, whose window is 500,000; gpt-6-luna's input takes 258,400
// at most (95% of 272,000). With nobody to make it short (auto_compaction is
// off), the turn on gpt-6-luna sends nothing, records
// the user's input, and says why; so does the next one there. Back on
// gpt-6.1-sol, the next turn's request carries that input.
func TestSwitchTooLarge(t *testing.T) {
	m := modeltest.New(t, using(modeltest.Answer("一。"), 300_000), modeltest.Answer("三。"))
	cfg := catalogConfig(m)
	cfg.AutoCompact.Off = true
	cfg.Engine.ModelName = "gpt-6.1-sol"
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	turn(t, s, "第一轮")
	switchTo(t, s, "gpt-6-luna")
	done := turn(t, s, "第二轮")
	var tooLarge *TooLargeError
	if !errors.As(done.Err, &tooLarge) {
		t.Fatalf("turn on gpt-6-luna: %v, want a TooLargeError", done.Err)
	}
	if tooLarge.Model != "gpt-6-luna" || tooLarge.Previous != "gpt-6.1-sol" || tooLarge.Limit != 258_400 ||
		tooLarge.Tokens <= 300_000 || tooLarge.Tokens > 300_100 {
		t.Errorf("TooLargeError %+v: want gpt-6-luna after gpt-6.1-sol, limit 258400, a few tokens over 300000", tooLarge)
	}
	if done.Result.Requests != 0 {
		t.Errorf("sent %d requests, want none", done.Result.Requests)
	}
	if msg := done.Err.Error(); !strings.Contains(msg, "switch back to gpt-6.1-sol") {
		t.Errorf("error %q says nothing of switching back", msg)
	}
	// Still on gpt-6-luna, the next turn is refused too: the refused one
	// left the last turn's model as it was.
	if again := turn(t, s, "还是第二轮"); !errors.As(again.Err, &tooLarge) || again.Result.Requests != 0 {
		t.Fatalf("again on gpt-6-luna: %d requests, %v; want a TooLargeError", again.Result.Requests, again.Err)
	}
	switchTo(t, s, "gpt-6.1-sol")
	if done := turn(t, s, "第三轮"); done.Err != nil {
		t.Fatalf("back on gpt-6.1-sol: %v", done.Err)
	}
	ps := m.Prompts()
	if len(ps) != 2 {
		t.Fatalf("%d requests, want 2", len(ps))
	}
	if got := texts(ps[1].Input); !slices.Contains(got, "第二轮") || !slices.Contains(got, "第三轮") {
		t.Errorf("the last request's messages %q: want the refused turn's input in it", got)
	}
}

// texts are the texts of the messages in items.
func texts(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		if it.Type == "message" && len(it.Content) > 0 {
			out = append(out, it.Content[0].Text)
		}
	}
	return out
}

// TestSwitchFits: what fits goes out; and with no smaller window, there is
// nothing to check: gpt-6-sol's window is gpt-6-luna's, and the history
// would not have fitted there either. It would be made short (Lesson 96): not
// here.
func TestSwitchFits(t *testing.T) {
	for _, tt := range []struct {
		name, from string
		tokens     int
	}{
		{"fits in the smaller window", "gpt-6.1-sol", 200_000},
		{"the same window", "gpt-6-sol", 300_000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, using(modeltest.Answer("一。"), tt.tokens), modeltest.Answer("二。"))
			cfg := catalogConfig(m)
			cfg.AutoCompact.Off = true
			cfg.Engine.ModelName = tt.from
			s := Start(t.Context(), cfg)
			next(t, s)
			turn(t, s, "第一轮")
			switchTo(t, s, "gpt-6-luna")
			if done := turn(t, s, "第二轮"); done.Err != nil || done.Result.Requests != 1 {
				t.Fatalf("turn on gpt-6-luna: %d requests, %v; want it sent", done.Result.Requests, done.Err)
			}
		})
	}
}

// TestSwitchCountsWhatCameAfter: the last reply counted 258,000 tokens,
// under the limit; the input that came after it, 4,000 bytes, about
// 1,000 tokens, is what does not fit.
func TestSwitchCountsWhatCameAfter(t *testing.T) {
	m := modeltest.New(t, using(modeltest.Answer("一。"), 258_000))
	cfg := catalogConfig(m)
	cfg.AutoCompact.Off = true
	cfg.Engine.ModelName = "gpt-6.1-sol"
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "第一轮")
	switchTo(t, s, "gpt-6-luna")
	done := turn(t, s, strings.Repeat("a", 4000))
	var tooLarge *TooLargeError
	if !errors.As(done.Err, &tooLarge) || tooLarge.Tokens < 259_000 {
		t.Fatalf("turn on gpt-6-luna: %v, want a TooLargeError counting about 259,000 tokens", done.Err)
	}
}

// TestSwitchCountsLogs: what came after the last reply is 32,000 bytes of a
// log: some 14,000 tokens, where a token for every 4 bytes would be 8,000, and
// would have sent a request the model cannot take. Lesson 88.
func TestSwitchCountsLogs(t *testing.T) {
	m := modeltest.New(t, using(modeltest.Answer("一。"), 246_500))
	cfg := catalogConfig(m)
	cfg.AutoCompact.Off = true
	cfg.Engine.ModelName = "gpt-6.1-sol"
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "第一轮")
	switchTo(t, s, "gpt-6-luna")
	log := strings.Repeat("2031-05-05 17:02:00 id=50231 store=S02 fen=4747 status=paid\n", 32_000/60)
	done := turn(t, s, log)
	var tooLarge *TooLargeError
	if !errors.As(done.Err, &tooLarge) || tooLarge.Tokens < 259_000 || tooLarge.Tokens > 262_000 {
		t.Fatalf("turn on gpt-6-luna: %v, want a TooLargeError counting about 260,000 tokens", done.Err)
	}
}

// TestSwitchKeepsReasoning: kcodex sends the history whole on any model:
// the reasoning gpt-6-luna wrote goes to gpt-5.6-luna too, and the server
// drops it (model_mismatch); back on gpt-6-luna, it reads it again. The
// replies say what was dropped.
func TestSwitchKeepsReasoning(t *testing.T) {
	m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		r := modeltest.Items(modeltest.Reasoning(p.Model), modeltest.Message("final_answer", "好。"))
		return r.Completing(func(c *codexapi.Completed) { c.InputTransformations = modeltest.Dropped(p) })
	})
	s := Start(t.Context(), catalogConfig(m))
	next(t, s)
	var dropped []map[string]int
	read := func(text string) {
		r, err := s.StartTurn(t.Context(), text)
		if err != nil {
			t.Fatal(err)
		}
		for {
			ev := next(t, s)
			if te, ok := ev.Msg.(TurnEvent); ok {
				if rr, ok := te.Event.(engine.ReplyReceived); ok {
					dropped = append(dropped, rr.Reply.DroppedReasoning())
				}
			}
			if _, ok := ev.Msg.(TurnComplete); ok && ev.ID == r.TurnID {
				return
			}
		}
	}
	read("第一轮")
	switchTo(t, s, "gpt-5.6-luna")
	read("第二轮")
	switchTo(t, s, "gpt-6-luna")
	read("第三轮")
	ps := m.Prompts()
	for i, want := range []int{0, 1, 2} {
		if got := count(ps[i].Input, "reasoning"); got != want {
			t.Errorf("request %d carried %d reasoning items, want %d", i+1, got, want)
		}
	}
	want := []map[string]int{nil, {"model_mismatch": 1}, {"model_mismatch": 1}}
	if !slices.EqualFunc(dropped, want, maps.Equal) {
		t.Errorf("dropped %v, want %v", dropped, want)
	}
}

// count is how many of items are of type typ.
func count(items []codexapi.Item, typ string) int {
	var n int
	for _, it := range items {
		if it.Type == typ {
			n++
		}
	}
	return n
}

// TestSwitchWebSocketWhole: over a WebSocket, a request carries on from
// the last reply only while nothing but the input changed (Lesson 32). The
// first request on another model goes whole, on the same connection; so
// does the first one back. The server would carry on across models, and
// drop the reasoning all the same; Codex does not ask it to either.
func TestSwitchWebSocketWhole(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	ws := &model.WebSocket{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 2 * time.Second}}
	t.Cleanup(func() { _ = ws.Close() })
	cfg := config(ws)
	c := models.BundledCatalog()
	cfg.Lookup = func(name string) models.Info { return c.Lookup(name, models.Bundled) }
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "第一轮")
	turn(t, s, "第二轮")
	switchTo(t, s, "gpt-5.6-luna")
	turn(t, s, "第三轮")
	switchTo(t, s, "gpt-6-luna")
	turn(t, s, "第四轮")
	type sent struct {
		model    string
		conn     int
		previous bool
	}
	var got []sent
	for _, r := range srv.Requests() {
		if !r.Handshake {
			got = append(got, sent{srv.Prompts()[len(got)].Model, r.Websocket, r.PreviousResponseID != ""})
		}
	}
	want := []sent{{"gpt-6-luna", 1, false}, {"gpt-6-luna", 1, true}, {"gpt-5.6-luna", 1, false}, {"gpt-6-luna", 1, false}}
	if !slices.Equal(got, want) {
		t.Errorf("over the wire %+v,\nwant %+v", got, want)
	}
}
