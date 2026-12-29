package kcodex_test

import (
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 83: what the model is told of how things are now, all of it by one
// way.

// TestWorldSaid is a session that is told everything there is to tell, and
// then everything that changes: the snapshot is what it sent before all that
// was put in one place, letter for letter, and it still sends that.
func TestWorldSaid(t *testing.T) {
	home := t.TempDir()
	write(t, home, map[string]string{"AGENTS.md": "提交说明用英文写。\n"})
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	w, store := &wall{at: evening}, threadstore.NewMemory(nil)
	cfg := atShop(t, m, w)
	cfg.Store, cfg.AgentsMD = store, &kcodex.AgentsMD{Home: home}
	cfg.DeveloperInstructions, cfg.ManagedInstructions = "回答写短一点。", "不要连生产库。"
	open := func() *kcodex.Agent {
		t.Helper()
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	s := open().Start(t.Context())
	say(t, s, "在吗")
	say(t, s, "还在吗") // nothing changed

	// The directory, the day and the rules, at once.
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Cwd: kcodex.Value("/Users/lin/blog")}); err != nil {
		t.Fatal(err)
	}
	w.set(evening.Add(24 * time.Hour))
	write(t, home, map[string]string{"AGENTS.md": "提交说明用中文写。\n"})
	say(t, s, "换了一个项目")

	// Resumed, with other instructions; then with none, and no rules either.
	resume := func() {
		t.Helper()
		id := s.ID()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		var err error
		if s, err = open().ResumeID(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
	}
	cfg.DeveloperInstructions, cfg.ManagedInstructions = "回答写长一点。", "只读生产库。"
	resume()
	say(t, s, "接着来")
	cfg.DeveloperInstructions, cfg.ManagedInstructions = "", ""
	write(t, home, map[string]string{"AGENTS.md": ""})
	w.set(time.Time{}) // the clock has stopped
	resume()
	say(t, s, "都撤了")
	modeltest.MatchSnapshot(t, "world_said", m.Prompts())
}
