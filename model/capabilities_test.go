package model_test

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestCapabilities: a Model that does not say carries all of them; Chat
// carries none. Limit turns off in the catalog's entry what the Model's
// API cannot carry, and only that.
func TestCapabilities(t *testing.T) {
	if c := model.CapabilitiesOf(model.Streaming{}); c != model.AllCapabilities {
		t.Errorf("Streaming: %+v", c)
	}
	if c := model.CapabilitiesOf(modeltest.New(t)); c != model.AllCapabilities {
		t.Errorf("the fake: %+v", c)
	}
	chat := model.CapabilitiesOf(model.Chat{})
	if chat.ReasoningSummaries || chat.ResponsesLite || chat.EffortUpdates || chat.Compaction || chat.API != "Chat Completions" {
		t.Errorf("Chat: %+v", chat)
	}
	entry := models.BundledCatalog().Lookup("gpt-6.2-sol", models.Bundled)
	if !entry.SupportsReasoningSummaryParameter || !entry.UseResponsesLite || !entry.SupportsReasoningEffortUpdates {
		t.Fatalf("the catalog's gpt-6.2-sol: %+v", entry)
	}
	if got := model.AllCapabilities.Limit(entry); got.Slug != entry.Slug || !got.UseResponsesLite ||
		!got.SupportsReasoningSummaryParameter || !got.SupportsReasoningEffortUpdates {
		t.Errorf("all of them: %+v", got)
	}
	got := chat.Limit(entry)
	if got.SupportsReasoningSummaryParameter || got.UseResponsesLite || got.SupportsReasoningEffortUpdates {
		t.Errorf("under Chat: %+v", got)
	}
	if got.ContextWindow != entry.ContextWindow || got.DefaultReasoningLevel != entry.DefaultReasoningLevel {
		t.Errorf("under Chat, the rest changed: %+v", got)
	}
}

// TestCapabilitiesWarnings: a summary the user asked for, that the API
// does not carry, is a warning; none asked, or "none", is not.
func TestCapabilitiesWarnings(t *testing.T) {
	chat := model.CapabilitiesOf(model.Chat{})
	want := []string{`model_reasoning_summary = "auto" is ignored: the Chat Completions API has no summaries of the reasoning`}
	if got := chat.Warnings(models.Requested{Summary: "auto"}); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	for _, r := range []models.Requested{{}, {Summary: "none"}, {Effort: "high", Verbosity: "low"}} {
		if got := chat.Warnings(r); got != nil {
			t.Errorf("%+v: %q", r, got)
		}
	}
	if got := model.AllCapabilities.Warnings(models.Requested{Summary: "auto"}); got != nil {
		t.Errorf("Responses: %q", got)
	}
}

// TestCapabilitiesToolImages: only the Responses API takes a picture in a
// tool's result. Lesson 59.
func TestCapabilitiesToolImages(t *testing.T) {
	if !model.CapabilitiesOf(model.Streaming{}).ToolImages || model.CapabilitiesOf(model.Chat{}).ToolImages {
		t.Error("ToolImages: Responses has it, Chat Completions has not")
	}
}
