package kcodex_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestResume: a session closed, then opened again from its file, goes on
// where it was, at every layer: the model reads the first turn, the turn
// is the second, the requests carry the session's id, and the lines go
// on in the same file. While it runs, no one else can open the file to
// write it. Lesson 39.
func TestResume(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "sessions")
			cfg := kcodex.Config{SessionsDir: dir, Instructions: "回答只用一句话。"}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg}, modeltest.Answer("记住了。"))
			if _, err := h.Run("我喜欢蓝色，记住。"); err != nil {
				t.Fatal(err)
			}
			path, id := h.Session.RolloutPath(), h.Session.ID()
			if err := h.Session.Close(); err != nil {
				t.Fatal(err)
			}

			saved, err := rollout.Open(path, rollout.LockDir(dir))
			if err != nil {
				t.Fatal(err)
			}
			h2 := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg, Resume: saved},
				modeltest.Answer("蓝色。"))
			if _, err := rollout.Open(path, rollout.LockDir(dir)); !errors.Is(err, rollout.ErrLocked) {
				t.Errorf("Open while it runs: %v, want ErrLocked", err)
			}
			res, err := h2.Run("我喜欢什么颜色？")
			if err != nil {
				t.Fatal(err)
			}
			if res.TurnID != "2" || h2.Session.ID() != id || h2.Session.RolloutPath() != path {
				t.Errorf("turn %q, session %s, file %s; want turn 2 of %s, in %s",
					res.TurnID, h2.Session.ID(), h2.Session.RolloutPath(), id, path)
			}
			var said []string
			for _, it := range h2.Prompts()[0].Input {
				if it.Type == "message" {
					said = append(said, it.Role+" "+it.Content[0].Text)
				}
			}
			want := []string{"developer 回答只用一句话。", "user 我喜欢蓝色，记住。", "assistant 记住了。", "user 我喜欢什么颜色？"}
			if !slices.Equal(said, want) {
				t.Errorf("the request after the resume says %q, want %q", said, want)
			}
			if md := h2.Metas()[0]; md != nil && (md.SessionID != id || md.TurnID != "2") {
				t.Errorf("request metadata: session %s, turn %s; want %s, 2", md.SessionID, md.TurnID, id)
			}
			if err := h2.Session.Close(); err != nil {
				t.Fatal(err)
			}
			again, err := rollout.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(again.Lines); n <= len(saved.Lines) || again.Lines[n-1].Ordinal != uint64(n-1) {
				t.Errorf("%d lines after the resume, %d before; the last numbered %d", n, len(saved.Lines),
					again.Lines[n-1].Ordinal)
			}
		})
	}
}

// TestResumeUnanswered: the file ends with a call and no output, as a
// process killed while the tool ran leaves it. At every layer the next
// request carries the call answered "aborted": a fake that holds to the
// API's rule takes it.
func TestResumeUnanswered(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "sessions")
			id := "019b4a2e-0000-7000-8000-000000000039"
			rec, err := rollout.New(dir, rollout.SessionMeta{ID: id, Cwd: "/work"}, rollout.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if err := rec.Persist(); err != nil {
				t.Fatal(err)
			}
			call := modeltest.Call("call_1", "read_file", `{"path":"notes.md"}`)
			if err := rec.Append(
				rollout.Item{Type: rollout.ResponseItemLine, Payload: codexapi.UserMessage("看看 notes.md")},
				rollout.Item{Type: rollout.ResponseItemLine, Payload: call},
			); err != nil {
				t.Fatal(err)
			}
			if err := rec.Close(); err != nil {
				t.Fatal(err)
			}
			saved, err := rollout.Open(rec.Path(), rollout.LockDir(dir))
			if err != nil {
				t.Fatal(err)
			}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{SessionsDir: dir}, Resume: saved},
				modeltest.Answer("上次没读完，我再读一次。"))
			if _, err := h.Run("接着来"); err != nil {
				t.Fatal(err)
			}
			in := h.Prompts()[0].Input
			if len(in) != 4 || in[2].Type != "function_call_output" || in[2].CallID != "call_1" || in[2].Output != "aborted" {
				t.Errorf("request after the resume: %+v; want the call answered \"aborted\" right after it", in)
			}
		})
	}
}
