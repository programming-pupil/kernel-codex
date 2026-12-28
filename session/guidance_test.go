package session

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestGuidanceFollowsTheModel: a filter stops an answer in each turn, and
// the model is told of it in the words its entry has when the turn starts.
// What an earlier turn was told stays as it was said, whatever the entry
// says now. Words too long are not used, with a warning. Lesson 79.
func TestGuidanceFollowsTheModel(t *testing.T) {
	filtered := modeltest.Reply{End: &codexapi.StreamError{Event: "response.incomplete", Code: "content_filter", Message: "stopped"}}
	entries := []*string{ptr("第一种说法。"), ptr("第二种说法。"), nil, ptr(strings.Repeat("长", 171))} // 513 bytes
	var script []modeltest.Reply
	for range entries {
		script = append(script, filtered, modeltest.Answer("好。"))
	}
	m := modeltest.New(t, script...)
	entry := entries[0] // the turns are one after the other
	cfg := config(m)
	cfg.Engine.Retry = engine.Retry{Max: 1, Wait: func(int) time.Duration { return 0 }}
	cfg.Lookup = func(name string) models.Info {
		info := models.BundledCatalog().Lookup(name, models.Bundled)
		info.ModelMessages.ContentFilterGuidance = entry
		return info
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	next(t, s) // SessionConfigured
	var warnings []string
	for _, entry = range entries {
		if _, err := s.StartTurn(t.Context(), "问"); err != nil {
			t.Fatal(err)
		}
		for done := false; !done; {
			switch msg := next(t, s).Msg.(type) {
			case TurnEvent:
				if w, ok := msg.Event.(engine.Warning); ok {
					warnings = append(warnings, w.Message)
				}
			case TurnComplete:
				if done = true; msg.Err != nil {
					t.Fatal(msg.Err)
				}
			}
		}
	}
	prompts := m.Prompts()
	var told []string
	for _, it := range prompts[len(prompts)-1].Input {
		if it.From == string(fragment.ContentFilter) {
			body, _ := fragment.Body(fragment.ContentFilter, it.Content[0].Text)
			told = append(told, strings.TrimSpace(body))
		}
	}
	if want := []string{"第一种说法。", "第二种说法。", fragment.ContentFilterGuidance, fragment.ContentFilterGuidance}; !slices.Equal(told, want) {
		t.Errorf("told %q,\nwant %q", told, want)
	}
	if want := []string{"model catalog: gpt-6-luna: content_filter_guidance has 513 bytes, more than 512: none is used"}; !slices.Equal(warnings, want) {
		t.Errorf("warnings %q,\nwant %q", warnings, want)
	}
}

func ptr(s string) *string { return &s }
