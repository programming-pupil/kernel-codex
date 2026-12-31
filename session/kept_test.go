package session

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/shorten"
)

// Lesson 105: when the server had the conversation last.

// TestWarmupThatFailed: 40 minutes after the last request, and 20 after a warmup. If that came to
// nothing, the server has nothing of the conversation, and what is old goes.
func TestWarmupThatFailed(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		shut bool // it never ends
		want int
	}{
		"it was read":     {nil, false, 0},
		"it failed":       {errors.New("down"), false, 2},
		"it was given up": {nil, true, 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := modeltest.NewFunc(t, looksUp)
				w := &warming{Model: m, err: tt.err}
				if tt.shut {
					w.gate = modeltest.NewGate()
				}
				s, _, _ := archive(t, nil, func(c *Config) { c.Engine.Model = w })
				hears(t, s, "4")
				time.Sleep(20 * time.Minute)
				submit(t, s, Prewarm{})
				time.Sleep(20 * time.Minute)
				n := len(m.Prompts())
				hears(t, s, "0")
				if short, _ := shortIn(m.Prompts()[n].Input); short != tt.want {
					t.Errorf("%d are short, want %d", short, tt.want)
				}
			})
		})
	}
}

// TestLongReply: the server has read the conversation when it was asked, and not when it was
// done with the answer ten minutes later.
func TestLongReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		s, m, _ := archive(t, func(n int, p model.Prompt) modeltest.Reply {
			r := looksUp(n, p)
			if len(p.Input) == 10 { // the answer
				time.AfterFunc(10*time.Minute, g.Open)
				return r.Hold(0, g)
			}
			return r
		})
		start, err := s.StartTurn(t.Context(), "4")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Minute)
		toEnd(t, s, start.TurnID)
		time.Sleep(25 * time.Minute)
		hears(t, s, "0")
		if short, _ := shortIn(m.Prompts()[5].Input); short != 2 {
			t.Errorf("%d are short 35 minutes after the last request", short)
		}
	})
}

// TestKeptForTwelveHours: those begin with the first request, and the ones after it do not begin
// them anew. A session resumed from its file knows when that was.
func TestKeptForTwelveHours(t *testing.T) {
	for name, resumed := range map[string]bool{"the session": false, "resumed": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				keep := func(c *Config) { c.Engine.CacheTTL = promptcache.TTL12h }
				cached := func(n int, p model.Prompt) modeltest.Reply {
					return looksUp(n, p).Completing(func(c *codexapi.Completed) {
						if len(p.Input) > 2 {
							c.Usage.InputTokensDetails.CachedTokens = 1_024
						}
					})
				}
				s, _, path := archive(t, cached, keep)
				hears(t, s, "4")
				time.Sleep(11 * time.Hour)
				evs := hears(t, s, "0")
				if told := of[engine.Shortened](evs); len(told) != 0 {
					t.Fatalf("after 11 hours: %+v", told)
				}
				if resumed {
					r, _ := fromFile(t, path)
					if err := s.ShutdownAndWait(t.Context()); err != nil {
						t.Fatal(err)
					}
					s, _, _ = archive(t, cached, keep, func(c *Config) { c.Restored = r })
				}
				time.Sleep(2 * time.Hour)
				evs = hears(t, s, "0")
				if told := of[engine.Shortened](evs); len(told) != 1 || told[0].Why != shorten.Cold {
					t.Errorf("after 13 hours, two after the last request: %+v", told)
				}
			})
		})
	}
}
