package kcodex_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 23: a session's settings change while it runs.

// settingsConfig is an Agent that starts on gpt-6-luna, medium, and may
// switch to gpt-5.5 and nothing else.
var settingsConfig = kcodex.Config{
	ModelName:     "gpt-6-luna",
	Effort:        "medium",
	AllowedModels: []string{"gpt-6-luna", "gpt-5.5"},
}

// askedFor is the model and the effort of each request the model got.
func askedFor(h *kcodextest.Harness) []string {
	var got []string
	for _, p := range h.Prompts() {
		effort := ""
		if p.Reasoning != nil {
			effort = p.Reasoning.Effort
		}
		got = append(got, p.Model+"/"+effort)
	}
	return got
}

// TestUpdateSettings, at both layers: a change while a turn runs is for
// the next turn; at the HTTP layer, the next request's JSON carries the
// new model and effort. A model the Agent does not allow is refused, and
// changes nothing, not even the effort that came with it.
func TestUpdateSettings(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			g := modeltest.NewGate()
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: settingsConfig},
				modeltest.Calls(modeltest.Call("c1", "list_dir", `{"path":"."}`)).Hold(0, g),
				modeltest.Answer("空的。"),
				modeltest.Answer("好。"))
			defer g.Open()
			turn := h.Start(context.Background(), "这里有什么？")
			g.Wait(t)

			_, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value("gpt-x"), Effort: kcodex.Value("low")})
			if !errors.Is(err, kcodex.ErrSettings) || !strings.Contains(err.Error(), `model "gpt-x" is not allowed: gpt-6-luna, gpt-5.5 are`) {
				t.Errorf("gpt-x: %v, want it refused", err)
			}
			st, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value("gpt-5.5"), Effort: kcodex.Value("low")})
			want := kcodex.Settings{Model: "gpt-5.5", Effort: "low", Approval: kcodex.ApprovalOnRequest}
			if err != nil || st != want || h.Session.Settings() != want {
				t.Errorf("gpt-5.5: %+v, %v; in force %+v; want %+v", st, err, h.Session.Settings(), want)
			}
			g.Open()
			if _, err := turn.Wait(); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Run("还有吗？"); err != nil {
				t.Fatal(err)
			}
			if got, want := askedFor(h), []string{"gpt-6-luna/medium", "gpt-6-luna/medium", "gpt-5.5/low"}; !slices.Equal(got, want) {
				t.Errorf("asked for %q, want %q", got, want)
			}
		})
	}
}

// TestRunWith: a turn that brings its own settings runs with them, and so
// does the next; a change that is refused runs no turn: no request goes
// out.
func TestRunWith(t *testing.T) {
	h := kcodextest.NewWith(t, kcodextest.Options{Config: settingsConfig},
		modeltest.Answer("一。"), modeltest.Answer("二。"))
	ctx := t.Context()
	if _, err := h.Session.RunWith(ctx, "简单说。", kcodex.SettingsUpdate{Effort: kcodex.Value("low")}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Session.RunWith(ctx, "用 gpt-x。", kcodex.SettingsUpdate{Model: kcodex.Value("gpt-x")}, nil); !errors.Is(err, kcodex.ErrSettings) {
		t.Errorf("gpt-x: %v, want ErrSettings", err)
	}
	if _, err := h.Run("再说一遍。"); err != nil {
		t.Fatal(err)
	}
	if got, want := askedFor(h), []string{"gpt-6-luna/low", "gpt-6-luna/low"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
}

// TestNewSettings: New checks the settings a session starts with, by the
// rules a change must pass.
func TestNewSettings(t *testing.T) {
	m := modeltest.New(t)
	for _, c := range []struct {
		cfg  kcodex.Config
		says string
	}{
		{kcodex.Config{ModelName: "gpt-x", AllowedModels: []string{"gpt-5.5"}}, `model "gpt-x" is not allowed`},
		{kcodex.Config{ModelName: "gpt-5.5", Approval: "sometimes"}, `approval "sometimes" is none of`},
		{kcodex.Config{ModelName: "gpt-5.5", Cwd: "work"}, `cwd "work" is not an absolute path`},
	} {
		c.cfg.Model = m
		if _, err := kcodex.New(c.cfg); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("New(%+v): %v, want an error that says %q", c.cfg, err, c.says)
		}
	}
}
