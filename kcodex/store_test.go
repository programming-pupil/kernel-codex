package kcodex

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Where the sessions are kept: Config.Store. Lesson 43.

// stores are the stores the tests of the Agent run on, each a new one.
var stores = map[string]func(t *testing.T) threadstore.Store{
	"local": func(t *testing.T) threadstore.Store {
		s, err := threadstore.NewLocal(filepath.Join(t.TempDir(), "sessions"), threadstore.LocalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	},
	"memory": func(t *testing.T) threadstore.Store { return threadstore.NewMemory(nil) },
}

// TestStore: a session goes on from where the store kept it: ResumeID
// reads back the first turn, and the model reads it with the second; the
// store has both turns. The same, whatever the store.
func TestStore(t *testing.T) {
	for name, open := range stores {
		t.Run(name, func(t *testing.T) {
			store := open(t)
			m := modeltest.New(t, modeltest.Answer("记住了。"), modeltest.Answer("蓝色。"))
			a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Store: store})
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			if _, err := s.Run(t.Context(), "我喜欢蓝色，记住。", nil); err != nil {
				t.Fatal(err)
			}
			id := s.ID()
			if (name == "memory") != (s.RolloutPath() == "") {
				t.Errorf("RolloutPath = %q: a file only for the local store", s.RolloutPath())
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			s2, err := a.ResumeID(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s2.Run(t.Context(), "我喜欢什么颜色？", nil); err != nil {
				t.Fatal(err)
			}
			if err := s2.Close(); err != nil {
				t.Fatal(err)
			}
			if got := modeltest.Snapshot(m.Prompts()[1:]); !strings.Contains(got, "我喜欢蓝色，记住。") ||
				!strings.Contains(got, "记住了。") {
				t.Errorf("the second turn's request does not carry the first turn:\n%s", got)
			}
			saved, err := store.Load(id)
			if err != nil {
				t.Fatal(err)
			}
			var turns []string
			for _, l := range saved.Lines {
				if l.Type == rollout.EventMsgLine && strings.Contains(string(l.Payload), `"task_started"`) {
					turns = append(turns, string(l.Payload))
				}
			}
			if len(turns) != 2 {
				t.Errorf("the store keeps %d turns, want 2: %q", len(turns), turns)
			}
		})
	}
}

// TestStoreOrSessionsDir: Config.Store and Config.SessionsDir are two
// ways to say where the sessions go: give one.
func TestStoreOrSessionsDir(t *testing.T) {
	_, err := New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna",
		Store: stores["local"](t), SessionsDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "one or the other") {
		t.Errorf("New with Store and SessionsDir: %v, want an error", err)
	}
}

// TestTurns: the Agent pages a session's turns, newest first, from its
// store, whatever it is: an open session too, as far as it has gone.
func TestTurns(t *testing.T) {
	for name, open := range stores {
		t.Run(name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Answer("一"), modeltest.Answer("二"), modeltest.Answer("三"))
			a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Store: open(t)})
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			defer func() { _ = s.Close() }()
			for _, q := range []string{"1", "2", "3"} {
				if _, err := s.Run(t.Context(), q, nil); err != nil {
					t.Fatal(err)
				}
			}
			var got []string
			p := threadstore.TurnsParams{Limit: 2}
			for {
				page, err := a.Turns(s.ID(), p)
				if err != nil {
					t.Fatal(err)
				}
				var ids []string
				for _, tu := range page.Turns {
					ids = append(ids, tu.ID+" "+tu.Status)
				}
				got = append(got, strings.Join(ids, ", "))
				if page.Next == "" {
					break
				}
				p.Cursor = page.Next
			}
			want := []string{"3 completed, 2 completed", "1 completed"}
			if !slices.Equal(got, want) {
				t.Errorf("pages %q, want %q", got, want)
			}
		})
	}
}

// TestResumeCompressed: a session not written to for a week, its file
// compressed (Lesson 43), goes on as any: ResumeID reads it, the model
// reads the first turn with the second, and the file is the .jsonl again.
func TestResumeCompressed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	m := modeltest.New(t, modeltest.Answer("记住了。"), modeltest.Answer("蓝色。"))
	a, err := New(Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "我喜欢蓝色，记住。", nil); err != nil {
		t.Fatal(err)
	}
	id, path := s.ID(), s.RolloutPath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	week := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(path, week, week); err != nil {
		t.Fatal(err)
	}
	if rep, err := rollout.Compress(t.Context(), dir, rollout.CompressOptions{}); err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}

	s2, err := a.ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Run(t.Context(), "我喜欢什么颜色？", nil); err != nil {
		t.Fatal(err)
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	if got := modeltest.Snapshot(m.Prompts()[1:]); !strings.Contains(got, "我喜欢蓝色，记住。") {
		t.Errorf("the second turn's request does not carry the first turn:\n%s", got)
	}
	if s2.RolloutPath() != path {
		t.Errorf("RolloutPath = %s, want %s", s2.RolloutPath(), path)
	}
	if _, err := os.Stat(path + rollout.CompressedExt); err == nil {
		t.Error("the .gz is still there")
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}
