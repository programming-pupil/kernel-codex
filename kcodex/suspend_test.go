package kcodex_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestSuspendRecover: a turn is suspended while the model is still
// thinking; its Run returns ErrSuspended, and the file is free at once.
// Resumed from it, the session goes on with the turn, at every layer:
// under its id, the user's input once in its request, asking for the
// access program it started with; the next turn is the second, and
// asks for none. Lesson 40.
func TestSuspendRecover(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "sessions")
			cfg := kcodex.Config{SessionsDir: dir, Instructions: "回答只用一句话。", AccessProgram: "standard"}
			g := modeltest.NewGate()
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg}, modeltest.Answer("读完了。").Hold(0, g))
			turn := h.Start(context.Background(), "把 go.mod 读一遍")
			g.Wait(t)
			id, err := h.Session.Suspend(context.Background())
			if err != nil || id != "1" {
				t.Fatalf("Suspend = %q, %v; want turn 1", id, err)
			}
			if _, err := turn.Wait(); !errors.Is(err, kcodex.ErrSuspended) {
				t.Fatalf("Run: %v, want ErrSuspended", err)
			}
			path := h.Session.RolloutPath()
			saved, err := rollout.Open(path, rollout.LockDir(dir)) // free before Close
			if err != nil {
				t.Fatal(err)
			}
			if err := h.Session.Close(); err != nil {
				t.Fatal(err)
			}
			if open := kcodex.OpenTurn(saved); open != "1" {
				t.Fatalf("OpenTurn = %q, want 1", open)
			}

			cfg.AccessProgram = ""
			h2 := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg, Resume: saved},
				modeltest.Answer("读完了。"), modeltest.Answer("好。"))
			res, err := h2.Session.Recover(context.Background(), "1", nil)
			if err != nil || res.TurnID != "1" || res.LastMessage != "读完了。" {
				t.Fatalf("Recover = %+v, %v", res, err)
			}
			if res, err := h2.Run("谢谢"); err != nil || res.TurnID != "2" {
				t.Fatalf("the next turn: %+v, %v", res, err)
			}
			if _, err := h2.Session.Recover(context.Background(), "1", nil); !errors.Is(err, kcodex.ErrNotRecoverable) {
				t.Errorf("Recover again: %v, want ErrNotRecoverable", err)
			}
			ps := h2.Prompts()
			if len(ps) != 2 || ps[0].AccessProgram != "standard" || ps[1].AccessProgram != "" {
				t.Fatalf("%d requests; want 2, asking standard, then none", len(ps))
			}
			var said []string
			for _, it := range ps[0].Input {
				if it.Type == "message" {
					said = append(said, it.Role+" "+it.Content[0].Text)
				}
			}
			if want := []string{"developer 回答只用一句话。", "user 把 go.mod 读一遍"}; !slices.Equal(said, want) {
				t.Errorf("the request going on says %q, want %q", said, want)
			}
			if md := h2.Metas()[0]; md != nil && md.TurnID != "1" {
				t.Errorf("request metadata: turn %s, want 1", md.TurnID)
			}
		})
	}
}

// TestSuspendIdle: with no turn running, Suspend suspends nothing, and
// the session goes on; with no file, it cannot.
func TestSuspendIdle(t *testing.T) {
	h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{SessionsDir: filepath.Join(t.TempDir(), "sessions")}},
		modeltest.Answer("好。"))
	if id, err := h.Session.Suspend(context.Background()); id != "" || err != nil {
		t.Fatalf("Suspend, idle = %q, %v; want nothing", id, err)
	}
	if _, err := h.Run("你好"); err != nil {
		t.Fatal(err)
	}

	g := modeltest.NewGate()
	h = kcodextest.New(t, kcodextest.Engine, modeltest.Answer("好。").Hold(0, g))
	turn := h.Start(context.Background(), "你好")
	g.Wait(t)
	if _, err := h.Session.Suspend(context.Background()); err == nil {
		t.Fatal("Suspend with no file: no error")
	}
	g.Open()
	if res, err := turn.Wait(); err != nil || res.LastMessage != "好。" {
		t.Fatalf("the turn after Suspend: %+v, %v", res, err)
	}
}
