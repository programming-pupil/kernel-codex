package kcodex_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestHandoverElsewhere: the model that answered last is known wherever the session goes on:
// resumed, forked, or taken back to where the conversation was still long and another's. The
// next turn, on a model that takes less, has it sum the conversation up. Lesson 98.
func TestHandoverElsewhere(t *testing.T) {
	const sol, luna = "gpt-6.1-sol", "gpt-6-luna"
	full := func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{InputTokens: 299_990, TotalTokens: 300_000} }
	summary := modeltest.Answer("## Task\n查端口\n## Next\n改掉它")
	for _, tt := range []struct {
		name string
		// goOn is how a, on luna, gets to a session where the conversation of id is sol's.
		goOn func(t *testing.T, a *kcodex.Agent, id string) (*kcodex.Session, error)
	}{
		{"resumed", func(t *testing.T, a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.ResumeID(t.Context(), id)
		}},
		{"forked", func(t *testing.T, a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Fork(t.Context(), id, kcodex.ForkParams{})
		}},
		{"forked, with a copy", func(t *testing.T, a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Fork(t.Context(), id, kcodex.ForkParams{Copy: true})
		}},
		{"made short, and taken back", func(t *testing.T, a *kcodex.Agent, id string) (*kcodex.Session, error) {
			s, err := a.ResumeID(t.Context(), id)
			if err != nil {
				return nil, err
			}
			if _, err := s.Run(t.Context(), "二", nil); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			return a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			replies := []modeltest.Reply{modeltest.Answer("一。").Completing(full), summary, modeltest.Answer("二。")}
			want := []string{sol, sol, luna}
			if tt.name == "made short, and taken back" {
				replies, want = append(replies, summary, modeltest.Answer("二。")), append(want, sol, luna)
			}
			m := modeltest.New(t, replies...)
			cfg := kcodex.Config{Model: m, ModelName: sol, Instructions: "你是跑堂。", SessionsDir: filepath.Join(t.TempDir(), "sessions")}
			a, err := kcodex.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			closedAtEnd(t, a)
			s := a.Start(t.Context())
			if _, err := s.Run(t.Context(), "一", nil); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			cfg.ModelName = luna
			if a, err = kcodex.New(cfg); err != nil {
				t.Fatal(err)
			}
			closedAtEnd(t, a)
			s, err = tt.goOn(t, a, s.ID())
			if err != nil {
				t.Fatal(err)
			}
			var by []string
			if _, err := s.Run(t.Context(), "二", func(ev kcodex.Event) {
				if c, ok := ev.(kcodex.Compacting); ok {
					by = append(by, c.By)
				}
			}); err != nil {
				t.Fatal(err)
			}
			var asked []string
			for _, p := range m.Prompts() {
				asked = append(asked, p.Model)
			}
			if !slices.Equal(asked, want) || !slices.Equal(by, []string{sol}) {
				t.Errorf("asked %q, want %q; said to be by %q", asked, want, by)
			}
		})
	}
}
