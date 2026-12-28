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

// TestModelInstructions: kcodex's own instructions if they are asked for,
// and speak of the tools the model of the session gets; the program's, if
// it has any; none if it asks for none.
func TestModelInstructions(t *testing.T) {
	has := func(names ...string) string {
		return instructions.Bundled(func(name string) bool { return slices.Contains(names, name) })
	}
	noShell := models.BundledCatalog()
	for i := range noShell.Models {
		noShell.Models[i].ShellType = models.ShellDisabled
	}
	both := []kcodex.Tool{kcodex.ExecCommand(), kcodex.ApplyPatch()}
	looks := []kcodex.Tool{kcodex.UpdatePlan()}
	tests := []struct {
		name string
		cfg  kcodex.Config
		want string
	}{
		{"runs commands", kcodex.Config{ModelInstructions: true, Tools: both}, has("exec_command", "apply_patch")},
		{"looks only", kcodex.Config{ModelInstructions: true, Tools: looks}, has()},
		{"a model without a shell", kcodex.Config{ModelInstructions: true, Tools: both, Catalog: &noShell}, has("apply_patch")},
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
