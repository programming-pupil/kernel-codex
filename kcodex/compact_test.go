package kcodex_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 95: Session.Compact.

var (
	wordy   = strings.Repeat("端口是 7311。", 100)
	summary = "## Task\n查端口"
)

// TestCompactWebSocket: over a WebSocket a request that only adds to the last
// one carries only what is new (Lesson 32). One after the summary took its place
// is another request, and goes whole: the server would else go on from the long
// conversation, and nothing would tell us. The ones after it go on again.
func TestCompactWebSocket(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("二。"), modeltest.Answer("三。"))
	sock := &model.WebSocket{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 5 * time.Second}}
	defer sock.Close()
	a, err := kcodex.New(kcodex.Config{Model: sock, ModelName: "fake", Tools: []kcodex.Tool{kcodex.UpdatePlan()}})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	run(t, s, "一")
	if _, err := s.Compact(t.Context(), "", nil); err != nil {
		t.Fatal(err)
	}
	run(t, s, "二")
	run(t, s, "三")
	var sent []string
	for _, r := range srv.Requests() {
		if r.Handshake {
			continue
		}
		what := "whole:"
		if r.PreviousResponseID != "" {
			what = "goes on:"
		}
		for _, it := range r.Input {
			switch text := it.Content[0].Text; {
			case strings.HasPrefix(text, "<conversation_summary>"):
				what += " summary"
			case strings.HasPrefix(text, "<compaction_prompt>"):
				what += " prompt"
			case text == wordy:
				what += " wordy"
			default:
				what += " " + text
			}
		}
		sent = append(sent, what)
	}
	if want := []string{"whole: 一", "whole: 一 wordy prompt", "whole: 一 summary 二", "goes on: 三"}; !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
}

// TestCompactSteered: words that come while the summary is written are not taken,
// and Steer says so as it does with no turn running: a Run takes them, once
// Compact is done.
func TestCompactSteered(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer(wordy), modeltest.Answer(summary).Hold(0, g), modeltest.Answer("好。"))
	a := forkAgent(t, filepath.Join(t.TempDir(), "sessions"), m, "low")
	s := a.Start(t.Context())
	defer s.Close()
	run(t, s, "一")
	done := make(chan error, 1)
	go func() { _, err := s.Compact(context.Background(), "", nil); done <- err }()
	g.Wait(t)
	if err := s.Steer(t.Context(), "对了"); !errors.Is(err, kcodex.ErrNoTurn) || !strings.Contains(err.Error(), "makes the conversation short") {
		t.Errorf("Steer = %v", err)
	}
	ran := make(chan error, 1)
	go func() { _, err := s.Run(context.Background(), "对了", nil); ran <- err }()
	g.Open()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
	if got := said(m.Prompts()[2]); len(got) < 4 || !strings.HasPrefix(got[2], "user <conversation_summary>") || got[3] != "user 对了" {
		t.Errorf("the turn after says %q", got)
	}
}

// TestCompactInterrupted: ctx ends, and nothing has changed; the errors a program
// can tell apart; and its own prompt.
func TestCompactInterrupted(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer(wordy), modeltest.Answer(summary).Hold(0, g), modeltest.Answer(strings.Repeat(wordy, 5)),
		modeltest.Answer("查端口，7311。"), modeltest.Answer("好。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", CompactPrompt: "\n用一句话说清楚。\n"})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	if _, err := s.Compact(t.Context(), "", nil); !errors.Is(err, kcodex.ErrNothingToCompact) {
		t.Errorf("a new session: %v", err)
	}
	run(t, s, "一")
	ctx, cancel := context.WithCancel(t.Context())
	go func() { g.Wait(t); cancel() }()
	if c, err := s.Compact(ctx, "", nil); !errors.Is(err, kcodex.ErrInterrupted) || c != (kcodex.Compacted{}) {
		t.Errorf("stopped: %+v, %v", c, err)
	}
	if _, err := s.Compact(t.Context(), "", nil); !errors.Is(err, kcodex.ErrNotShorter) {
		t.Errorf("a long summary: %v", err)
	}
	if c, err := s.Compact(t.Context(), "端口", nil); err != nil || c.Summary != "查端口，7311。" {
		t.Errorf("without headings, which this prompt does not ask for: %+v, %v", c, err)
	}
	last := m.Prompts()[3].Input
	if got := last[len(last)-1].Content[0].Text; !strings.HasPrefix(got, "<compaction_prompt>\n用一句话说清楚。\n\nThe user said what matters most") || !strings.HasSuffix(got, "\n端口\n</compaction_prompt>") {
		t.Errorf("asked with %q", got)
	}
	run(t, s, "二")
}
