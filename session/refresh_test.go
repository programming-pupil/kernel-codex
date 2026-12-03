package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestRefreshStale: a refresh from a config no longer in force changes
// nothing, and says Stale; from the one in force, it publishes.
func TestRefreshStale(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	read := s.Config() // both read it, then the file
	first, second := *read, *read
	first.InstantInterrupt = true
	second.Instructions = "the second one read the file first, and is late"
	if got := s.Refresh(read, first); got != Published {
		t.Fatalf("first: %v", got)
	}
	if got := s.Refresh(read, second); got != Stale {
		t.Fatalf("second: %v, want stale", got)
	}
	if c := s.Config(); !c.InstantInterrupt || c.Instructions != read.Instructions {
		t.Errorf("in force: %+v", c)
	}
	// Read again, and start over.
	again := s.Config()
	second = *again
	second.Instructions = "read again"
	if got := s.Refresh(again, second); got != Published || s.Config().Instructions != "read again" || !s.Config().InstantInterrupt {
		t.Errorf("again: %v, %+v", got, s.Config())
	}
}

// TestRefreshNextTurn: a refresh while a turn runs is for the turns after
// it: the turn's next request still asks for the model it started with.
func TestRefreshNextTurn(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Items(modeltest.Call("c1", "lookup", `{}`)), modeltest.Answer("一。"), // the first turn: two requests
		modeltest.Answer("二。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	r, err := s.StartTurn(t.Context(), "第一轮")
	if err != nil {
		t.Fatal(err)
	}
	<-g.arrived // the turn's request is out, and waits
	cur := s.Config()
	next := *cur
	next.Engine.ModelName = "gpt-6-mini"
	if got := s.Refresh(cur, next); got != Published {
		t.Fatal(got)
	}
	close(g.gate)
	complete(t, s, r.TurnID)
	r, err = s.StartTurn(t.Context(), "第二轮")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, r.TurnID)
	var asked []string
	for _, p := range m.Prompts() {
		asked = append(asked, p.Model)
	}
	if want := []string{"gpt-6-luna", "gpt-6-luna", "gpt-6-mini"}; !slices.Equal(asked, want) {
		t.Errorf("models asked for: %q, want %q", asked, want)
	}
}

// TestRefreshWhileTurnsStart: refreshes come from a goroutine of their
// own while turns start one after the other. Under -race, nothing is
// read by one and written by the other without order: a turn reads the
// config it took as it started, and Refresh puts a new one in place of
// the old, never into it.
func TestRefreshWhileTurnsStart(t *testing.T) {
	const turns = 20
	var script []modeltest.Reply
	for range turns {
		script = append(script, modeltest.Answer("好。"))
	}
	s := Start(t.Context(), config(modeltest.New(t, script...)))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range turns {
			cur := s.Config()
			next := *cur
			next.InstantInterrupt = i%2 == 0
			_ = s.Refresh(cur, next) // Stale or not, all the same here
		}
	}()
	for range turns {
		r, err := s.StartTurn(t.Context(), "在吗")
		if err != nil {
			t.Fatal(err)
		}
		complete(t, s, r.TurnID)
	}
	<-done
}
