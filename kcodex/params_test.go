package kcodex_test

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 24: what the requests send, model by model.

// TestAgentParams, at both layers: the Agent's Summary, Verbosity and
// ServiceTier go into the requests as the model's entry takes them, the
// effort left out is the model's default; after a change of model, the
// next turn follows the new entry, which Session.Model says. The new
// model lists no tier: none is sent.
func TestAgentParams(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			cfg := kcodex.Config{ModelName: "gpt-6-luna", Summary: "concise", Verbosity: "medium", ServiceTier: "fast"}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg},
				modeltest.Answer("一。"), modeltest.Answer("二。"))
			if _, err := h.Run("第一问"); err != nil {
				t.Fatal(err)
			}
			u := kcodex.SettingsUpdate{Model: kcodex.Value("gpt-daybreak-blue-latest")}
			if _, err := h.Session.UpdateSettings(t.Context(), u); err != nil {
				t.Fatal(err)
			}
			if m := h.Session.Model(); m.Slug != "gpt-daybreak-blue-latest" || m.DefaultReasoningLevel != "low" {
				t.Errorf("Session.Model() %q %q, want gpt-daybreak-blue-latest low", m.Slug, m.DefaultReasoningLevel)
			}
			if _, err := h.Run("第二问"); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range h.Prompts() {
				var effort, summary, verbosity string
				if r := p.Reasoning; r != nil {
					effort, summary = r.Effort, r.Summary
				}
				if p.Text != nil {
					verbosity = p.Text.Verbosity
				}
				got = append(got, p.Model+"/"+effort+"/"+summary+"/"+verbosity+"/"+p.ServiceTier)
			}
			want := []string{"gpt-6-luna/medium/concise/medium/priority", "gpt-daybreak-blue-latest/low/concise/medium/"}
			if !slices.Equal(got, want) {
				t.Errorf("sent %q,\nwant %q", got, want)
			}
		})
	}
}

// TestNewChecksSummary: a summary that is not one of the four is refused
// when the Agent is made.
func TestNewChecksSummary(t *testing.T) {
	if _, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", Summary: "short"}); err == nil {
		t.Error("New with Summary short: no error")
	}
}
