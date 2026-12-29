package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 45: Agent.Fork.

// said is a request's input in a few words: a message as its role and
// text, a configuration_update as its effort.
func said(p model.Prompt) []string {
	var w []string
	for _, it := range p.Input {
		switch it.Type {
		case "message":
			text := it.Content[0].Text
			if strings.HasPrefix(text, "<turn_aborted>") {
				text = "<turn_aborted>"
			}
			w = append(w, it.Role+" "+text)
		case "configuration_update":
			w = append(w, "update "+it.Reasoning.Effort)
		default:
			w = append(w, it.Type)
		}
	}
	return w
}

// effort is the effort a request sends at the top level.
func effort(p model.Prompt) string {
	if p.Reasoning == nil {
		return ""
	}
	return p.Reasoning.Effort
}

// run runs a turn of s, failing the test if it fails.
func run(t *testing.T, s *kcodex.Session, prompt string) kcodex.Result {
	t.Helper()
	res, err := s.Run(t.Context(), prompt, nil)
	if err != nil {
		t.Fatalf("Run %q: %v", prompt, err)
	}
	return res
}

// forkAgent is an Agent on model m that keeps its sessions in dir, on a
// model that reads configuration_update items, with effort.
func forkAgent(t *testing.T, dir string, m model.Model, effort string) *kcodex.Agent {
	t.Helper()
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6.2-sol", Effort: effort,
		Instructions: "回答只用一句话。", SessionsDir: dir, Features: toolsAtHead})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestForkGoesApart: a fork starts with the history it took, under an id
// and in a file of its own, and its turns number on; the session forked
// goes on as before, and neither sees the other's turns after.
func TestForkGoesApart(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"),
		modeltest.Answer("分叉。"), modeltest.Answer("原来的。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	src := a.Start(t.Context())
	defer src.Close()
	run(t, src, "第一轮")
	run(t, src, "第二轮")
	for _, c := range []kcodex.ForkParams{{Before: "9"}, {Through: "9"}, {Through: "1", Before: "2"}} {
		if _, err := a.Fork(t.Context(), src.ID(), c); err == nil {
			t.Errorf("Fork %+v: no error", c)
		}
	}
	if _, err := a.Fork(t.Context(), "019b4a2e-0000-7000-8000-000000000009", kcodex.ForkParams{}); !errors.Is(err, kcodex.ErrNoSession) {
		t.Errorf("Fork of no session: %v, want ErrNoSession", err)
	}

	f, err := a.Fork(t.Context(), src.ID(), kcodex.ForkParams{Before: "2"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.ID() == src.ID() || f.RolloutPath() == src.RolloutPath() {
		t.Errorf("the fork is %s in %s: the source's own", f.ID(), f.RolloutPath())
	}
	if got := a.Sessions(); !slices.Contains(got, f.ID()) || !slices.Contains(got, src.ID()) {
		t.Errorf("the Agent has %q open, want both", got)
	}
	if res := run(t, f, "分叉问一句"); res.TurnID != "2" {
		t.Errorf("the fork's first turn is %q, want 2: on from the history it took", res.TurnID)
	}
	run(t, src, "第三轮")
	ps := m.Prompts()
	want := []string{"developer 回答只用一句话。", "user 第一轮", "update low", "assistant 一。", "user 分叉问一句"}
	if got := said(ps[2]); !slices.Equal(got, want) {
		t.Errorf("the fork's request says %q,\nwant %q", got, want)
	}
	if got := said(ps[3]); slices.Contains(got, "user 分叉问一句") || !slices.Contains(got, "user 第二轮") {
		t.Errorf("the source's next request says %q: the fork's turn in it, or its own second turn not", got)
	}
}

// TestForkKeepsPin: a fork of a session open on the Agent runs with its
// settings, and the effort its requests pinned: its first request starts
// as the source's last one did. A fork of the session from its file, by
// another Agent, pins afresh, with its own effort: its requests start
// otherwise.
func TestForkKeepsPin(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"),
		modeltest.Answer("开着分叉。"), modeltest.Answer("从文件分叉。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "medium")
	src := a.Start(t.Context())
	run(t, src, "第一轮")
	if _, err := src.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Effort: kcodex.Value("high")}); err != nil {
		t.Fatal(err)
	}
	run(t, src, "第二轮")
	open, err := a.Fork(t.Context(), src.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	if st := open.Settings(); st.Effort != "high" {
		t.Errorf("the fork of the open session runs with effort %q, want its source's, high", st.Effort)
	}
	run(t, open, "开着分叉")
	if err := open.Close(); err != nil {
		t.Fatal(err)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}

	b := forkAgent(t, dir, m, "high") // another process, its config's effort high
	fromFile, err := b.Fork(t.Context(), src.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer fromFile.Close()
	run(t, fromFile, "从文件分叉")

	ps := m.Prompts()
	if got := []string{effort(ps[0]), effort(ps[1]), effort(ps[2]), effort(ps[3])}; !slices.Equal(got, []string{"medium", "medium", "medium", "high"}) {
		t.Errorf("efforts sent at the top level %q, want medium, medium, medium (the pin kept), high (pinned afresh)", got)
	}
	if !prefix(t, ps[2].Input, ps[1].Input) {
		t.Fatalf("the open fork's request does not start with the source's last:\n%q\n%q", said(ps[2]), said(ps[1]))
	}
	if len(ps[3].Input) < len(ps[1].Input) {
		t.Fatalf("the fork from the file sent %q: shorter than the source's last request, %q", said(ps[3]), said(ps[1]))
	}
	if got, want := said(ps[2])[len(ps[1].Input):], []string{"assistant 二。", "user 开着分叉"}; !slices.Equal(got, want) {
		t.Errorf("the open fork's request goes on with %q, want %q", got, want)
	}
	if got, want := said(ps[3])[len(ps[1].Input):], []string{"assistant 二。", "user 从文件分叉", "update high"}; !slices.Equal(got, want) {
		t.Errorf("the fork from the file goes on with %q, want %q: a new baseline", got, want)
	}
}

// prefix: in starts with p, byte for byte as sent.
func prefix(t *testing.T, in, p []codexapi.Item) bool {
	t.Helper()
	if len(in) < len(p) {
		return false
	}
	a, err := json.Marshal(in[:len(p)])
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(a) == string(b)
}

// TestForkMidTurn: a session forked while a turn of it runs: the fork
// takes what the turn wrote so far, and says it was stopped there, in
// its history for the model and in its file; the source's turn goes on
// and ends, and is the source's alone.
func TestForkMidTurn(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("原来的。").Hold(0, g),
		modeltest.Answer("分叉。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	src := a.Start(t.Context())
	defer src.Close()
	run(t, src, "第一轮")
	done := make(chan error, 1)
	go func() { _, err := src.Run(context.Background(), "第二轮", nil); done <- err }()
	g.Wait(t) // the second turn's request is out: its input is in the file
	if _, err := a.Fork(t.Context(), src.ID(), kcodex.ForkParams{Through: "2"}); !errors.Is(err, threadstore.ErrTurnInProgress) {
		t.Errorf("Fork through the turn running: %v, want ErrTurnInProgress", err)
	}
	f, err := a.Fork(t.Context(), src.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g.Open()
	if err := <-done; err != nil {
		t.Fatalf("the source's turn: %v", err)
	}
	run(t, f, "接着问")
	ps := m.Prompts()
	want := []string{"developer 回答只用一句话。", "user 第一轮", "update low", "assistant 一。",
		"user 第二轮", "user <turn_aborted>", "user 接着问"}
	if got := said(ps[2]); !slices.Equal(got, want) {
		t.Errorf("the fork's request says %q,\nwant %q", got, want)
	}
	saved, err := rollout.Load(f.RolloutPath())
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, l := range saved.Lines {
		if l.Type == rollout.EventMsgLine && strings.Contains(string(l.Payload), `"turn_aborted"`) {
			events = append(events, string(l.Payload))
		}
	}
	if len(events) != 1 || !strings.Contains(events[0], `"turn_id":"2"`) {
		t.Errorf("the fork's file says of turn 2: %q, want one turn_aborted", events)
	}
}
