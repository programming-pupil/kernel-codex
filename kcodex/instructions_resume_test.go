package kcodex_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestInstructionsAreKept: the first line of a session's file says what the
// session told the model, and who wrote it. Resumed, forked or rolled back,
// on an Agent that would start with others and on another model, the session's
// requests start with those it had; a fork's file says them too. Lesson 78.
func TestInstructionsAreKept(t *testing.T) {
	c := models.BundledCatalog()
	for i := range c.Models {
		own := "You are " + c.Models[i].Slug + "."
		c.Models[i].ModelMessages.InstructionsTemplate = &own
	}
	for _, tt := range []struct {
		name string
		cfg  kcodex.Config
		want *kcodex.BaseInstructions
	}{
		{"the model's", kcodex.Config{ModelInstructions: true},
			&kcodex.BaseInstructions{Text: "You are gpt-6-luna.", Provenance: rollout.Provenance{Type: "model", Model: "gpt-6-luna"}}},
		{"the program's", kcodex.Config{ModelInstructions: true, Instructions: "你是收银台。"},
			&kcodex.BaseInstructions{Text: "你是收银台。", Provenance: rollout.Provenance{Type: "custom"}}},
		{"none", kcodex.Config{}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "sessions")
			answers := func(n int) *modeltest.Model {
				var rs []modeltest.Reply
				for range n {
					rs = append(rs, modeltest.Answer("好。"))
				}
				return modeltest.New(t, rs...)
			}
			first, later := answers(1), answers(3)
			tt.cfg.Model, tt.cfg.ModelName, tt.cfg.Catalog, tt.cfg.SessionsDir = first, "gpt-6-luna", &c, dir
			a, err := kcodex.New(tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			run(t, s, "一")
			id, path := s.ID(), s.RolloutPath()
			check := func(what string, s *kcodex.Session) {
				t.Helper()
				if got := s.Instructions(); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("%s: the session says %+v, want %+v", what, got, tt.want)
				}
				meta, err := rollout.ReadMeta(s.RolloutPath())
				if err != nil || !reflect.DeepEqual(meta.BaseInstructions, tt.want) {
					t.Errorf("%s: the file says %+v, %v, want %+v", what, meta.BaseInstructions, err, tt.want)
				}
			}
			check("started", s)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			b, err := kcodex.New(kcodex.Config{Model: later, ModelName: "gpt-6-sol", Catalog: &c, SessionsDir: dir,
				ModelInstructions: true, Instructions: "你是仓库。"})
			if err != nil {
				t.Fatal(err)
			}
			fork, err := b.Fork(t.Context(), id, kcodex.ForkParams{Before: "1"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = fork.Close() })
			check("forked", fork)
			run(t, fork, "二")
			saved, err := rollout.Open(path, rollout.LockDir(dir))
			if err != nil {
				t.Fatal(err)
			}
			again, err := b.Resume(t.Context(), saved)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = again.Close() })
			check("resumed", again)
			run(t, again, "三")
			back, err := b.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = back.Close() })
			check("rolled back", back)
			run(t, back, "四")

			want := ""
			if tt.want != nil {
				want = tt.want.Text
			}
			for i, got := range firstWords(append(first.Prompts(), later.Prompts()...)) {
				if strings.HasPrefix(got, "<model_instructions>") {
					got = "" // the Agent's, told a session that had none and no turn left (Lesson 84)
				}
				if got != want {
					t.Errorf("request %d starts with %q, want %q", i, got, want)
				}
			}
		})
	}
}
