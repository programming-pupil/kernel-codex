package session

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestCacheKeyWarmup: the warmup goes under the key the turn after it does:
// under another, what it got ready is not found. Lesson 77.
func TestCacheKeyWarmup(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。"))}
	cfg := catalogConfig(m.Model)
	cfg.Engine.Model = m
	s := Start(t.Context(), cfg)
	next(t, s)
	submit(t, s, Prewarm{})
	startTurn(t, s, "你好")
	if warm, turn := m.warmed()[0].CacheKey, m.CacheKeys()[0]; warm != s.ID() || turn != s.ID() {
		t.Errorf("the warmup's key is %q, the turn's %q; want %s", warm, turn, s.ID())
	}
}
