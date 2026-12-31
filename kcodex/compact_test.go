package kcodex_test

import (
	"context"
	"errors"
	"os"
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

// TestCompactBySealed: the server makes the conversation short, over HTTP and over a
// WebSocket. The request that asks it goes on from the last one with a single item; what
// comes back goes out as it came, in the next request, which is whole; and the ones after
// it go on again. The server here is as strict as the real one with what it is sent back.
// A session resumed from the file, one forked from it, and one rolled back. Lesson 102.
func TestCompactBySealed(t *testing.T) {
	for _, socket := range []bool{false, true} {
		sealed := modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_000))
		srv := apitest.New(t, modeltest.Answer(wordy), sealed, modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"), modeltest.Answer("五。"), modeltest.Answer("六。"))
		client := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 5 * time.Second}
		var m model.Model = model.Streaming{Client: client}
		if socket {
			sock := &model.WebSocket{Client: client}
			defer sock.Close()
			m = sock
		}
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{kcodex.UpdatePlan()}, CompactBy: kcodex.ByServer, SessionsDir: filepath.Join(t.TempDir(), "sessions")})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		run(t, s, "一")
		c, err := s.Compact(t.Context(), "", nil)
		if err != nil || c.Sealed == nil || c.Sealed.Model != "gpt-6-luna" || c.Sealed.Chars != 1_000 || c.Summary != "" {
			t.Fatalf("%+v, %v", c, err)
		}
		saved, err := os.ReadFile(s.RolloutPath())
		if err != nil || !strings.Contains(string(saved), `"sealed_by":{"model":"gpt-6-luna","comp_hash":"3000","provider":"openai"}`) {
			t.Errorf("the file does not say who can read it: %v\n%s", err, saved)
		}
		run(t, s, "二")
		run(t, s, "三")
		id := s.ID()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		again, err := a.ResumeID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		run(t, again, "四")
		if err := again.Close(); err != nil {
			t.Fatal(err)
		}
		fork, err := a.Fork(t.Context(), id, kcodex.ForkParams{})
		if err != nil {
			t.Fatal(err)
		}
		run(t, fork, "五")
		if err := fork.Close(); err != nil {
			t.Fatal(err)
		}
		long, err := a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 4})
		if err != nil {
			t.Fatal(err)
		}
		run(t, long, "六")
		if err := long.Close(); err != nil {
			t.Fatal(err)
		}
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
				switch {
				case it.Type == "additional_tools": // where they are is tested elsewhere (Lesson 85)
				case it.Type != "message":
					what += " " + it.Type
				case it.Content[0].Text == wordy:
					what += " wordy"
				default:
					what += " " + it.Content[0].Text
				}
			}
			sent = append(sent, what)
		}
		want := []string{"whole: 一", "goes on: compaction_trigger", "whole: 一 compaction 二", "goes on: 三",
			"goes on: 四", "whole: 一 compaction 二 二。 三 三。 四 四。 五", "whole: 一 wordy 六"}
		if !socket {
			want[1], want[3], want[4] = "whole: 一 wordy compaction_trigger", "whole: 一 compaction 二 二。 三", "whole: 一 compaction 二 二。 三 三。 四"
		}
		if !slices.Equal(sent, want) {
			t.Errorf("socket %v: sent %q, want %q", socket, sent, want)
		}
	}
	if _, err := kcodex.New(kcodex.Config{Model: model.Chat{}, ModelName: "fake", CompactBy: kcodex.ByServer}); err == nil || !strings.Contains(err.Error(), "CompactBy") {
		t.Errorf("over Chat Completions: %v", err)
	}
	if _, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "fake", CompactBy: "v2"}); err == nil || !strings.Contains(err.Error(), "CompactBy") {
		t.Errorf("by somebody else: %v", err)
	}
}
