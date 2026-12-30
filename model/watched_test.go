package model

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// able is a Model that can do all a Model can.
type able struct {
	did []string
	err error
}

func (a *able) Stream(context.Context, Prompt) (Stream, error) {
	if a.err != nil {
		return nil, a.err
	}
	return Replay(codexapi.Created{ResponseID: "r"},
		codexapi.OutputItemDone{Item: codexapi.Item{Type: "function_call", Name: "look"}},
		codexapi.Completed{Usage: &codexapi.Usage{InputTokens: 7}}), nil
}
func (a *able) Capabilities() Capabilities { return Chat{}.Capabilities() }
func (a *able) FallBack() bool             { a.did = append(a.did, "fall back"); return true }
func (a *able) Prewarm(context.Context, Prompt) (*Warmed, error) {
	a.did = append(a.did, "prewarm")
	return &Warmed{Model: "able"}, nil
}
func (a *able) Close() error { a.did = append(a.did, "close"); return nil }

// TestWatched: the request is shown before it goes, the reply once it is
// whole; all else is the Model's, and a Model that can do no more
// than answer is one still. Lesson 77.
func TestWatched(t *testing.T) {
	m := &able{}
	var seen []string
	w := &Watched{Model: m,
		Sent: func(req codexapi.ResponsesRequest) { seen = append(seen, "sent "+req.Model) },
		Replied: func(req codexapi.ResponsesRequest, reply *codexapi.Response) {
			if reply.Usage.InputTokens != 7 || len(reply.Output) != 1 || reply.Output[0].Name != "look" {
				t.Errorf("the reply is shown as %+v", reply)
			}
			seen = append(seen, "replied "+req.Model)
		}}
	s, err := w.Stream(context.Background(), Prompt{Model: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Collect(s); err != nil || r.Usage.InputTokens != 7 {
		t.Errorf("the reply: %+v, %v", r, err)
	}
	m.err = errors.New("no line")
	if _, err := w.Stream(context.Background(), Prompt{Model: "b"}); !errors.Is(err, m.err) {
		t.Errorf("%v, want the Model's error", err)
	}
	if want := []string{"sent a", "replied a", "sent b"}; !slices.Equal(seen, want) {
		t.Errorf("shown %q, want %q", seen, want)
	}
	if got := CapabilitiesOf(w); got != m.Capabilities() {
		t.Errorf("capabilities %+v", got)
	}
	sent, err := w.Prewarm(context.Background(), Prompt{})
	if err != nil || sent == nil || sent.Model != "able" {
		t.Errorf("Prewarm: %+v, %v", sent, err)
	}
	if !w.FallBack() || w.Close() != nil ||
		!slices.Equal(m.did, []string{"prewarm", "fall back", "close"}) {
		t.Errorf("the Model was asked to %q", m.did)
	}
	plain := &Watched{Model: Streaming{}}
	if sent, err := plain.Prewarm(context.Background(), Prompt{}); sent != nil || err != nil || plain.FallBack() || plain.Close() != nil {
		t.Error("a Model that can only answer does more")
	}
}
