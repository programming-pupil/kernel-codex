package session

import (
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// prefixConfig is catalogConfig with prefixes for the tools' descriptions
// in some models' entries.
func prefixConfig(m *modeltest.Model, prefixes map[string]string) Config {
	cfg := catalogConfig(m)
	tool := lookup
	tool.Description = "Looks a thing up."
	cfg.Engine.Tools = []codexapi.Tool{tool}
	entry := cfg.Lookup
	cfg.Lookup = func(name string) models.Info {
		info := entry(name)
		if p := prefixes[name]; p != "" {
			info.ModelMessages.Tools.Prefixes = map[string]string{"lookup": p}
		}
		return info
	}
	return cfg
}

// TestPrefixesFollowTheModel: each turn's requests describe the tools as
// the entry of its model has them: with the prefix, without one once the
// model is changed, with it again back on the first. A prefix too long is
// left out, with a warning, and the turn goes on. Lesson 58.
func TestPrefixesFollowTheModel(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	s := Start(t.Context(), prefixConfig(m, map[string]string{
		"gpt-6-luna":  "Look here first.",
		"gpt-6.2-sol": strings.Repeat("x", 300),
	}))
	next(t, s) // SessionConfigured
	var warnings []string
	for i, name := range []string{"gpt-6-luna", "gpt-5.6-sol", "gpt-6-luna", "gpt-6.2-sol"} {
		if i > 0 {
			if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value(name)}); err != nil {
				t.Fatal(err)
			}
		}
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
					t.Errorf("%s: %v", name, msg.Err)
				}
			}
		}
	}
	var got []string
	for _, p := range m.Prompts() {
		got = append(got, p.Tools[0].Description)
	}
	const own = "Looks a thing up."
	if want := []string{"Look here first.\n\n" + own, own, "Look here first.\n\n" + own, own}; !reflect.DeepEqual(got, want) {
		t.Errorf("descriptions %q, want %q", got, want)
	}
	want := []string{"model catalog: gpt-6.2-sol: the prefixes for the tools' descriptions take 302 bytes, more than 256: none is used"}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings %q, want %q", warnings, want)
	}
}

// TestPrewarmHasPrefixes: the warmup describes the tools as the turn after
// it does. One word else, and what it got ready is for another request.
func TestPrewarmHasPrefixes(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。"))}
	cfg := prefixConfig(m.Model, map[string]string{"gpt-6-luna": "Look here first."})
	cfg.Engine.Model = m
	s := Start(t.Context(), cfg)
	next(t, s)
	submit(t, s, Prewarm{})
	startTurn(t, s, "你好")
	warm, turn := m.warmed()[0].Tools, m.Prompts()[0].Tools
	if !strings.HasPrefix(warm[0].Description, "Look here first.") || !reflect.DeepEqual(warm, turn) {
		t.Errorf("the warmup has the tools\n%+v\nthe turn\n%+v", warm, turn)
	}
}
