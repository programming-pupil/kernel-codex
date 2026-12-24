package kcodex_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestToolsFor: a program asks what any model gets, not only the one the
// Agent starts its sessions with; ToolSpecs stay the tools' own. Lesson 58.
func TestToolsFor(t *testing.T) {
	c := models.BundledCatalog()
	for i := range c.Models {
		if c.Models[i].Slug == "gpt-6-sol" {
			c.Models[i].ModelMessages.Tools.Prefixes = map[string]string{"update_plan": "For long tasks."}
		}
	}
	agent, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", Catalog: &c,
		Tools: []kcodex.Tool{kcodex.UpdatePlan()}})
	if err != nil {
		t.Fatal(err)
	}
	own := agent.ToolSpecs()[0].Description
	for name, want := range map[string]string{"gpt-6-luna": own, "gpt-6-sol": "For long tasks.\n\n" + own} {
		got, err := agent.ToolsFor(name)
		if err != nil || len(got) != 1 || got[0].Description != want {
			t.Errorf("ToolsFor(%s) = %+v, %v; want the description %q", name, got, err, want)
		}
	}
}
