package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/dynamic"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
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

// TestForkMemoryTools: the copy in memory an ephemeral fork is forked from
// has the tools the session has now, not those of its first line; also if
// it was rolled back since they were replaced, and its lines, from two
// files, say more than one thing. Lesson 67.
func TestForkMemoryTools(t *testing.T) {
	tool := func(name string) []dynamic.Tool {
		return []dynamic.Tool{dynamic.Function(name, "", `{"type":"object"}`)}
	}
	for _, back := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), rollout.SubDir)
		st, err := threadstore.NewLocal(dir, threadstore.LocalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		meta := storetest.Meta("019b4a2e-0000-7000-8000-000000000001")
		meta.SetDynamicTools(tool("first"))
		th, err := st.Create(meta)
		if err != nil {
			t.Fatal(err)
		}
		if err := th.Persist(); err != nil {
			t.Fatal(err)
		}
		for n, name := range []string{"second", "third"} {
			if err := th.Append(rollout.ToolsReplaced(meta.ID, tool(name))); err != nil {
				t.Fatal(err)
			}
			storetest.Turn(t, th, n+1, "task_complete")
		}
		if err := th.Append(rollout.ToolsReplaced(meta.ID, tool("fourth"))); err != nil {
			t.Fatal(err)
		}
		if err := th.Close(); err != nil {
			t.Fatal(err)
		}
		if back {
			if _, err := st.Rollback(threadstore.RollbackParams{ID: meta.ID, Turns: 1}); err != nil {
				t.Fatal(err)
			}
		}
		src, err := findForkSource(dir, nil, meta.ID, "", true)
		if err != nil {
			t.Fatal(err)
		}
		m, err := src.memory()
		if err != nil {
			t.Fatal(err)
		}
		saved, err := m.Load(meta.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ts := saved.HostTools(); len(ts) != 1 || ts[0].Name != "fourth" {
			t.Errorf("rolled back %v: in memory it has %+v, want fourth", back, ts)
		}
	}
}
