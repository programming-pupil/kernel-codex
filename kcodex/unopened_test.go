package kcodex_test

import (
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
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 103, whole: a server as strict as the real one, a session's file, and a model that
// cannot open what the server made.

// wordsOf is a request in a few words: what the user said, "wordy" for the long answer,
// the types of other items, "asks" for the request for a summary.
func wordsOf(in []codexapi.Item) string {
	var w []string
	for _, it := range in {
		switch {
		case it.Type == "additional_tools":
		case it.Type != "message":
			w = append(w, it.Type)
		case it.Content[0].Text == wordy:
			w = append(w, "wordy")
		case strings.HasPrefix(it.Content[0].Text, "<compaction_prompt>"):
			w = append(w, "asks")
		case strings.HasPrefix(it.Content[0].Text, "<conversation_summary>"):
			w = append(w, "summary")
		case it.Role != "developer":
			w = append(w, it.Content[0].Text)
		}
	}
	return strings.Join(w, " ")
}

// TestReopened: the server has made the conversation short with gpt-6-luna. Another model goes
// on: in the session, in one resumed, in a fork of a fork, whose own file has nothing of what
// was said, in one rolled back to where it was short, kept in a file and in memory. gpt-5.5
// cannot open it, as the catalog says; of gpt-5.4-nano it says nothing, and the server does.
// Each time what was said is read, all of it, and the next turn goes on from the summary.
func TestReopened(t *testing.T) {
	ways := map[string]func(*testing.T, *kcodex.Agent, *kcodex.Session) *kcodex.Session{
		"in the session": func(_ *testing.T, _ *kcodex.Agent, s *kcodex.Session) *kcodex.Session { return s },
		"resumed": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session) *kcodex.Session {
			shut(t, s)
			return must(t)(a.ResumeID(t.Context(), s.ID()))
		},
		"a fork of a fork": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session) *kcodex.Session {
			shut(t, s)
			f := must(t)(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{}))
			shut(t, f)
			return must(t)(a.Fork(t.Context(), f.ID(), kcodex.ForkParams{}))
		},
		"rolled back": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session) *kcodex.Session {
			shut(t, s)
			return must(t)(a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}))
		},
	}
	for way, open := range ways {
		for _, to := range []string{"gpt-5.5", "gpt-5.4-nano"} {
			for _, socket := range []bool{false, true} {
				t.Run(strings.Join([]string{way, to, map[bool]string{false: "HTTP", true: "WebSocket"}[socket]}, ", "), func(t *testing.T) {
					t.Parallel()
					reopened(t, open, way == "rolled back", to, socket)
				})
			}
		}
	}
}

func shut(t *testing.T, s *kcodex.Session) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T) func(*kcodex.Session, error) *kcodex.Session {
	return func(s *kcodex.Session, err error) *kcodex.Session {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

func reopened(t *testing.T, open func(*testing.T, *kcodex.Agent, *kcodex.Session) *kcodex.Session, back bool, to string, socket bool) {
	srv := apitest.New(t, modeltest.Answer(wordy), modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_000)), modeltest.Answer("二。"),
		modeltest.Answer("## Task\n查端口"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	client := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 5 * time.Second}
	var m model.Model = model.Streaming{Client: client}
	if socket {
		sock := &model.WebSocket{Client: client}
		defer sock.Close()
		m = sock
	}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", CompactBy: kcodex.ByServer}
	if socket { // and here, for once, nothing is kept on the disk
		cfg.Store = threadstore.NewMemory(nil)
	} else {
		cfg.SessionsDir = filepath.Join(t.TempDir(), "sessions")
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	run(t, s, "一")
	if c, err := s.Compact(t.Context(), "", nil); err != nil || c.Sealed == nil {
		t.Fatalf("%+v, %v", c, err)
	}
	run(t, s, "二")
	s = open(t, a, s)
	defer s.Close()
	before := len(srv.Prompts())
	var evs []kcodex.Event
	res, err := s.RunWith(t.Context(), "三", kcodex.SettingsUpdate{Model: kcodex.Value(to)}, func(ev kcodex.Event) { evs = append(evs, ev) })
	if err != nil || res.LastMessage != "三。" {
		t.Fatalf("%+v, %v", res, err)
	}
	run(t, s, "四")
	second, said := " 二 二。", " 二"
	if back {
		second, said = "", ""
	}
	want := []string{"一 wordy" + second + " asks", "一" + said + " summary 三", "一" + said + " summary 三 三。 四"}
	if to == "gpt-5.4-nano" { // it is sent it once
		want = append([]string{"一 compaction" + second + " 三"}, want...)
	}
	var sent []string
	for _, p := range srv.Prompts()[before:] {
		if p.Model != to {
			t.Errorf("%s was asked", p.Model)
		}
		sent = append(sent, wordsOf(p.Input))
	}
	if !slices.Equal(sent, want) {
		t.Errorf("sent\n%q\nwant\n%q", sent, want)
	}
	i := slices.IndexFunc(evs, func(ev kcodex.Event) bool { _, ok := ev.(kcodex.Compacting); return ok })
	if i < 0 {
		t.Fatal("nobody says that it is made short")
	}
	c := evs[i].(kcodex.Compacting)
	var ae *codexapi.APIError
	if c.Unopened == nil || c.Unopened.Model != "gpt-6-luna" || c.Reads < 500 || errors.As(c.Unopened.Said, &ae) != (to == "gpt-5.4-nano") {
		t.Errorf("%+v, %+v", c, c.Unopened)
	}
}
