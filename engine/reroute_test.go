package engine_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 36

// from says the reply was written by model m, as a server says it.
func from(m string, r modeltest.Reply) modeltest.Reply {
	r.Header = http.Header{codexapi.ServerModelHeader: {m}}
	return r
}

// reroutes gives the turn a Notify that keeps the Rerouted events, and
// returns them.
func reroutes(cfg *engine.Config) func() []string {
	var mu sync.Mutex
	var got []string
	cfg.Notify = func(ev engine.Event) {
		if r, ok := ev.(engine.Rerouted); ok {
			mu.Lock()
			got = append(got, fmt.Sprintf("%d %s->%s", r.N, r.From, r.To))
			mu.Unlock()
		}
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// TestReroutedOncePerTurn: both replies of the turn come from another
// model. The turn says so once, for the first; it goes on asking for its
// own model, and puts nothing about it in the history.
func TestReroutedOncePerTurn(t *testing.T) {
	m := modeltest.New(t,
		from("gpt-6-safe", modeltest.Calls(open("call_1", "C"))),
		from("gpt-6-safe", modeltest.Answer("数字是 7319。")),
	)
	cfg, _ := newTurn(m)
	got := reroutes(&cfg)
	h := newHistory()

	if _, err := engine.RunTurn(context.Background(), cfg, h, "C 盒子里是什么？"); err != nil {
		t.Fatal(err)
	}
	if g := got(); len(g) != 1 || g[0] != "1 fake->gpt-6-safe" {
		t.Errorf("reroutes: %q", g)
	}
	for i, p := range m.Prompts() {
		if p.Model != "fake" {
			t.Errorf("request %d asked for %q", i+1, p.Model)
		}
	}
	for _, it := range h.ForPrompt() {
		for _, c := range it.Content {
			if strings.Contains(c.Text, "gpt-6-safe") {
				t.Errorf("history has %q", c.Text)
			}
		}
	}
	if s := types(h.ForPrompt()); s != "message message function_call function_call_output message" {
		t.Errorf("history: %s", s)
	}
}

// TestReroutedLaterReply: the first reply is the model's own, the second
// is not: the turn says so for reply 2.
func TestReroutedLaterReply(t *testing.T) {
	m := modeltest.New(t,
		from("fake", modeltest.Calls(open("call_1", "C"))),
		from("gpt-6-safe", modeltest.Answer("数字是 7319。")),
	)
	cfg, _ := newTurn(m)
	got := reroutes(&cfg)

	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？"); err != nil {
		t.Fatal(err)
	}
	if g := got(); len(g) != 1 || g[0] != "2 fake->gpt-6-safe" {
		t.Errorf("reroutes: %q", g)
	}
}

// TestReroutedIgnoresCase: a name that differs only in letter case is the
// same model.
func TestReroutedIgnoresCase(t *testing.T) {
	m := modeltest.New(t, from("FAKE", modeltest.Answer("好。")))
	cfg, _ := newTurn(m)
	got := reroutes(&cfg)

	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "你好"); err != nil {
		t.Fatal(err)
	}
	if g := got(); len(g) != 0 {
		t.Errorf("reroutes: %q", g)
	}
}

// TestReroutedEachTurn: what a turn has told is its own: the next turn,
// rerouted again, says so again.
func TestReroutedEachTurn(t *testing.T) {
	m := modeltest.New(t,
		from("gpt-6-safe", modeltest.Answer("好。")),
		from("gpt-6-safe", modeltest.Answer("又好。")),
	)
	cfg, _ := newTurn(m)
	got := reroutes(&cfg)
	h := newHistory()

	for _, msg := range []string{"你好", "再来"} {
		if _, err := engine.RunTurn(context.Background(), cfg, h, msg); err != nil {
			t.Fatal(err)
		}
	}
	if g := got(); len(g) != 2 || g[0] != "1 fake->gpt-6-safe" || g[1] != "1 fake->gpt-6-safe" {
		t.Errorf("reroutes: %q", g)
	}
}

// saying puts the events evs at the head of reply r, as a server says
// them before the reply.
func saying(r modeltest.Reply, evs ...codexapi.Event) modeltest.Reply {
	r.Events = append(append([]codexapi.Event(nil), evs...), r.Events...)
	return r
}

// TestSafetyNotesInTurn: both replies of the turn say the server
// recommends a verification, and that its checks take longer. The turn
// passes the buffering on each time, with the model it asked for; the
// recommendation, once.
func TestSafetyNotesInTurn(t *testing.T) {
	verify := codexapi.VerificationRecommended{Programs: []string{codexapi.TrustedAccessForCyber}}
	buffering := codexapi.SafetyBuffering{UseCases: []string{"cyber"}, Reasons: []string{"user_risk"}, FasterModel: "gpt-fast"}
	m := modeltest.New(t,
		saying(modeltest.Calls(open("call_1", "C")), verify, buffering),
		saying(modeltest.Answer("数字是 7319。"), verify, buffering),
	)
	cfg, _ := newTurn(m)
	var mu sync.Mutex
	var got []string
	cfg.Notify = func(ev engine.Event) {
		mu.Lock()
		defer mu.Unlock()
		switch ev := ev.(type) {
		case engine.VerificationRecommended:
			got = append(got, fmt.Sprintf("verify %d %v", ev.N, ev.Programs))
		case engine.SafetyBuffering:
			got = append(got, fmt.Sprintf("buffering %d %s %s", ev.N, ev.Model, ev.FasterModel))
		}
	}

	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？"); err != nil {
		t.Fatal(err)
	}
	want := "verify 1 [trusted_access_for_cyber] | buffering 1 fake gpt-fast | buffering 2 fake gpt-fast"
	mu.Lock()
	defer mu.Unlock()
	if s := strings.Join(got, " | "); s != want {
		t.Errorf("got %q, want %q", s, want)
	}
}
