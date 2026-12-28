package main

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 78: the instructions of kcodex exec.

// toldFirst is the text of the first developer message of input: the
// instructions.
func toldFirst(t *testing.T, input []codexapi.Item) string {
	t.Helper()
	for _, it := range input {
		if it.Type == "message" && it.Role == "developer" {
			return it.Content[0].Text
		}
	}
	t.Fatalf("no instructions in %+v", input)
	return ""
}

// TestExecInstructions: exec starts a session with kcodex's own
// instructions, and kcodex debug prompt-input shows the same: what the
// tools of the run can do is said, and what they cannot is not.
func TestExecInstructions(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	execRun(t, "你好")
	told := toldFirst(t, m.Prompts()[0].Input)
	items, _, _ := promptInput(t, "你好")
	if shown := toldFirst(t, items); shown != told {
		t.Errorf("exec says\n%s\nprompt-input shows\n%s", told, shown)
	}
	if !strings.HasPrefix(told, "你是 kcodex") || !strings.Contains(told, "你跑不了命令") || strings.Contains(told, "`rg`") {
		t.Errorf("without a tool that runs commands, exec says\n%s", told)
	}
	items, _, _ = promptInput(t, "-yolo", "你好")
	if told := toldFirst(t, items); strings.Contains(told, "你跑不了命令") || !strings.Contains(told, "`rg`") {
		t.Errorf("with one, exec says\n%s", told)
	}
}
