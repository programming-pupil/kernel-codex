package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestExecResumeHostsSession: a session some program started with tools of
// its own (Lesson 66), gone on with by kcodex exec, which runs none: it
// says so, the model does not get them, and the turn runs. The next exec
// says it again: the session still has them.
func TestExecResumeHostsSession(t *testing.T) {
	home := configHome(t, "", "")
	a, err := kc.New(kc.Config{Model: modeltest.New(t, modeltest.Answer("在。")), ModelName: "fake",
		SessionsDir: filepath.Join(home, rollout.SubDir),
		RunDynamicTool: func(context.Context, kc.DynamicToolCall) (kc.ToolResult, error) {
			return kc.ToolResult{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.StartWith(t.Context(), kc.StartOptions{DynamicTools: []kc.DynamicTool{
		kc.DynamicNamespace("till", "The till.", kc.DynamicFunction("refund", "Pays money back.", `{"type":"object"}`))}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(t.Context(), "在吗", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Answer("还在。"), modeltest.Answer("一直在。"))
	useModel(t, m)
	workDir(t)
	for range 2 {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"exec", "resume", s.ID(), "还在吗"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		if want := "warning: This session was started by a program with tools of its own, which nobody runs here. The model does not have them: till.refund.\n"; strings.Count(stderr.String(), want) != 1 {
			t.Errorf("stderr:\n%s\nwant once %q", stderr.String(), want)
		}
	}
	for _, p := range m.Prompts() {
		for _, tool := range p.Tools {
			if tool.Name == "till" {
				t.Error("the model has the till")
			}
		}
	}
}
