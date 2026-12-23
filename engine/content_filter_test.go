package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 36

var filtered = &codexapi.StreamError{Event: "response.incomplete", Code: "content_filter",
	Message: "the reply stopped before it was finished"}

// said is what the last items of a request say, a line each: the role and
// the first words of a message, the type of anything else.
func said(items []codexapi.Item, n int) string {
	var s []string
	for _, it := range items[len(items)-n:] {
		if it.Type == "message" && len(it.Content) > 0 {
			text, _, _ := strings.Cut(it.Content[0].Text, "\n")
			s = append(s, it.Role+" "+text)
			continue
		}
		s = append(s, it.Type)
	}
	return strings.Join(s, " | ")
}

// TestContentFilterGuidance: a content filter stops the answer twice, the
// first time after some of it came. Each time the turn tells the model, in
// the history, and sends the request again; what came stays. The third
// answer gets through. Codex's own test does the same
// (core/tests/suite/scenarios_content_filter.rs).
func TestContentFilterGuidance(t *testing.T) {
	partly := modeltest.Reply{Events: []codexapi.Event{
		codexapi.Created{ResponseID: "resp_1"},
		codexapi.OutputItemDone{Item: modeltest.Message("final_answer", "我可以帮你看这个话题。")},
	}, End: filtered}
	m := modeltest.New(t, partly, modeltest.Reply{End: filtered}, modeltest.Answer("换个说法：……"))
	cfg, _ := newTurn(m)
	cfg.Process = engine.Streaming
	cfg.Retry = quick
	h := newHistory()

	res, err := engine.RunTurn(context.Background(), cfg, h, "帮我看看这个话题。")
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 3 || res.LastMessage != "换个说法：……" {
		t.Fatalf("result %+v", res)
	}
	p := m.Prompts()
	for i, want := range []string{
		"user 帮我看看这个话题。",
		"user 帮我看看这个话题。 | assistant 我可以帮你看这个话题。 | developer <content_filter_guidance>",
		"assistant 我可以帮你看这个话题。 | developer <content_filter_guidance> | developer <content_filter_guidance>",
	} {
		if got := said(p[i].Input, strings.Count(want, " | ")+1); got != want {
			t.Errorf("request %d ends with %q, want %q", i+1, got, want)
		}
	}
	if g := p[1].Input[len(p[1].Input)-1].Content[0].Text; !strings.Contains(g, engine.ContentFilterGuidance) ||
		!strings.HasSuffix(g, "\n</content_filter_guidance>") {
		t.Errorf("guidance: %q", g)
	}
}

// TestContentFilterGivesUp: stopped each time, the request is sent as many
// times as the retries allow; the guidance stays in the history for the
// next turn, once a stop.
func TestContentFilterGivesUp(t *testing.T) {
	m := modeltest.New(t, modeltest.Reply{End: filtered}, modeltest.Reply{End: filtered}, modeltest.Reply{End: filtered})
	cfg, _ := newTurn(m)
	cfg.Retry = engine.Retry{Max: 2, Wait: quick.Wait}
	h := newHistory()

	_, err := engine.RunTurn(context.Background(), cfg, h, "帮我看看这个话题。")
	if err == nil || !strings.Contains(err.Error(), "content_filter") {
		t.Fatalf("err %v", err)
	}
	if n := len(m.Prompts()); n != 3 {
		t.Errorf("%d requests, want 3", n)
	}
	if got := said(h.ForPrompt(), 4); got != "user 帮我看看这个话题。 | developer <content_filter_guidance> | "+
		"developer <content_filter_guidance> | developer <content_filter_guidance>" {
		t.Errorf("history ends with %q", got)
	}
}
