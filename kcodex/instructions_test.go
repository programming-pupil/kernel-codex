package kcodex_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/instructions"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/readonly"
)

// Lesson 78: the instructions a session starts with.

// told is what each request of h's session says first: the instructions,
// "" if its first message is the user's.
func told(h *kcodextest.Harness) []string { return firstWords(h.Prompts()) }

func firstWords(ps []model.Prompt) []string {
	var out []string
	for _, p := range ps {
		first := ""
		if len(p.Input) > 0 && p.Input[0].Role == "developer" {
			for _, c := range p.Input[0].Content {
				first += c.Text
			}
		}
		out = append(out, first)
	}
	return out
}

// TestModelInstructions: if they are asked for, the instructions the catalog
// has for the model, or kcodex's own, which speak of the tools the model of
// the session gets; the program's, if it has any; none if it asks for none.
func TestModelInstructions(t *testing.T) {
	has := func(names ...string) string {
		return instructions.Bundled(func(name string) bool { return slices.Contains(names, name) })
	}
	noShell := models.BundledCatalog()
	for i := range noShell.Models {
		noShell.Models[i].ShellType = models.ShellDisabled
	}
	its := func(prompt string) *models.Catalog {
		c := models.BundledCatalog()
		for i := range c.Models {
			if c.Models[i].Slug == "gpt-6-luna" {
				c.Models[i].ModelMessages.InstructionsTemplate = &prompt
			}
		}
		return &c
	}
	both := []kcodex.Tool{kcodex.ExecCommand(), kcodex.ApplyPatch()}
	looks := []kcodex.Tool{kcodex.UpdatePlan()}
	tests := []struct {
		name string
		cfg  kcodex.Config
		want string
	}{
		{"runs commands", kcodex.Config{ModelInstructions: true, BypassApprovals: true, Tools: both}, has("exec_command", "apply_patch")},
		{"runs what looks: nobody to ask", kcodex.Config{ModelInstructions: true, Tools: both}, has("exec_command", "apply_patch")},
		{"and that is off", kcodex.Config{ModelInstructions: true, ReadOnly: &readonly.List{}, Tools: both}, has("exec_command", "apply_patch")},
		{"looks only", kcodex.Config{ModelInstructions: true, Tools: looks}, has()},
		{"a model without a shell", kcodex.Config{ModelInstructions: true, Tools: both, Catalog: &noShell}, has("apply_patch")},
		{"the model's own", kcodex.Config{ModelInstructions: true, Tools: both, Catalog: its("You are Luna.")}, "You are Luna."},
		{"the model wants none", kcodex.Config{ModelInstructions: true, Tools: both, Catalog: its("")}, ""},
		{"the program's before the model's", kcodex.Config{ModelInstructions: true, Instructions: "你是收银台。", Catalog: its("You are Luna.")}, "你是收银台。"},
		{"the model's, not asked for", kcodex.Config{Tools: both, Catalog: its("You are Luna.")}, ""},
		{"the program's own", kcodex.Config{ModelInstructions: true, Instructions: "你是收银台。", Tools: both}, "你是收银台。"},
		{"none", kcodex.Config{Tools: both}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.ModelName = "gpt-6-luna"
			h := kcodextest.NewWith(t, kcodextest.Options{Config: tt.cfg}, modeltest.Answer("好。"))
			if _, err := h.Run("你好"); err != nil {
				t.Fatal(err)
			}
			if got := told(h); len(got) != 1 || got[0] != tt.want {
				t.Errorf("the model was told %q, want %q", got, tt.want)
			}
		})
	}
}

// TestInstructionsOfAHost: a session with tools of its own starts with the
// instructions too, and hears nothing of a command it cannot run, though the
// host has a tool of that name in a namespace.
func TestInstructionsOfAHost(t *testing.T) {
	ts := []kcodex.DynamicTool{kcodex.DynamicNamespace("till", "收银台",
		kcodex.DynamicFunction("exec_command", "开钱箱", `{"type":"object","properties":{}}`))}
	nobody := func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		return kcodex.ToolResult{}, errors.New("not called")
	}
	h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{ModelName: "gpt-6-luna", ModelInstructions: true,
		Tools: []kcodex.Tool{kcodex.UpdatePlan()}, RunDynamicTool: nobody}, Start: kcodex.StartOptions{DynamicTools: ts}},
		modeltest.Answer("好。"))
	if _, err := h.Run("你好"); err != nil {
		t.Fatal(err)
	}
	if got := told(h); len(got) != 1 || !strings.Contains(got[0], "你跑不了命令") {
		t.Errorf("the model was told %q", got)
	}
}

// TestInstructionsStay: a session's requests go on starting with the
// instructions it started with, though it goes to a model that has others; a
// new session on that model starts with those.
func TestInstructionsStay(t *testing.T) {
	c := models.BundledCatalog()
	for i := range c.Models {
		own := "You are " + c.Models[i].Slug + "."
		c.Models[i].ModelMessages.InstructionsTemplate = &own
	}
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	start := func(on string) *kcodex.Session {
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: on, Catalog: &c, ModelInstructions: true})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	s := start("gpt-6-luna")
	if _, err := s.Run(t.Context(), "一", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6-sol")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(t.Context(), "二", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := start("gpt-6-sol").Run(t.Context(), "三", nil); err != nil {
		t.Fatal(err)
	}
	ps := m.Prompts()
	if ps[1].Model != "gpt-6-sol" {
		t.Fatalf("the second request asks %s", ps[1].Model)
	}
	if got, want := firstWords(ps), []string{"You are gpt-6-luna.", "You are gpt-6-luna.", "You are gpt-6-sol."}; !slices.Equal(got, want) {
		t.Errorf("the model was told %q, want %q", got, want)
	}
}
