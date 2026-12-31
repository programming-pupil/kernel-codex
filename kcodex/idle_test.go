package kcodex_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestIdle: a program says nothing to its session for an hour. With the feature idle_compaction a
// summary is written meanwhile, and the next Run tells of it before it does anything else. The
// feature is off, and then nothing happens. Lesson 105.
func TestIdle(t *testing.T) {
	const began = "about 60,000 tokens, 5m0s before the cache may be gone"
	for name, tt := range map[string]struct {
		change func(*kcodex.Config)
		want   []string
	}{
		"off": {nil, []string{"request 1"}},
		"on": {func(c *kcodex.Config) { c.Features = map[string]bool{"idle_compaction": true} },
			[]string{"looked: " + began, "begun", "there, for 60,300", "put in, 1h0m0s after", "request 1"}},
		"earlier": {func(c *kcodex.Config) {
			c.Features, c.AutoCompact.Idle = map[string]bool{"idle_compaction": true}, 20*time.Minute
		}, []string{"looked: about 60,000 tokens, 20m0s before the cache may be gone", "begun", "there, for 60,300", "put in, 1h15m0s after", "request 1"}},
		"of more": {func(c *kcodex.Config) {
			c.Features, c.AutoCompact.IdleFrom = map[string]bool{"idle_compaction": true}, 100_000
		}, []string{"looked: " + began + ": too little to save", "request 1"}},
		"for one turn": {func(c *kcodex.Config) { c.Features, c.OneTurn = map[string]bool{"idle_compaction": true}, true }, []string{"request 1"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := aheadAgent(t, quarter(t), nil, func(c *kcodex.Config) {
					c.ModelOverrides = models.Overrides{}
					if tt.change != nil {
						tt.change(c)
					}
				})
				s := a.Start(t.Context())
				defer s.Close()
				if _, err := s.Run(t.Context(), "看一遍", nil); err != nil {
					t.Fatal(err)
				}
				time.Sleep(25 * time.Minute)
				synctest.Wait()
				time.Sleep(time.Hour)
				if got := tells(t, s, "接着看"); !slices.Equal(got, tt.want) {
					t.Errorf("%q\nwant %q", got, tt.want)
				}
			})
		})
	}
}

// quarter is a server that has all it is asked in its cache afterwards: a conversation of 60,000
// tokens.
func quarter(t *testing.T) model.Model {
	var mu sync.Mutex
	return modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		mu.Lock()
		defer mu.Unlock()
		r, total := modeltest.Answer("看完了。"), 60_000
		switch last := p.Input[len(p.Input)-1]; {
		case last.IsToolOutput():
		case strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>"):
			r, total = modeltest.Answer(summary), 60_300
		case len(p.Input) < 4:
			r = modeltest.Calls(modeltest.Call("call_1", "look", `{}`))
		}
		return r.Completing(func(c *codexapi.Completed) {
			c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
			c.Usage.InputTokensDetails.CacheWriteTokens = total - 10
		})
	})
}

// tells is what a Run says of the time in which nobody was there.
func tells(t *testing.T, s *kcodex.Session, prompt string) (out []string) {
	t.Helper()
	_, err := s.Run(context.Background(), prompt, func(ev kcodex.Event) {
		switch e := ev.(type) {
		case kcodex.IdleLook:
			out = append(out, fmt.Sprintf("looked: about %s tokens, %v before the cache may be gone", comma(e.Size.Total()+10), e.Left))
			if e.Not != "" {
				out[len(out)-1] += ": " + string(e.Not)
			}
		case kcodex.CompactingAhead:
			out = append(out, "begun")
		case kcodex.AheadReady:
			out = append(out, "there, for "+comma(e.Usage.TotalTokens))
		case kcodex.Compacted:
			out = append(out, "compacted")
			if a := e.Ahead; a != nil && a.Cold && a.Idle {
				out[len(out)-1] = fmt.Sprintf("put in, %v after", a.Away)
			}
		case kcodex.RequestSent:
			out = append(out, fmt.Sprint("request ", e.N))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func comma[N int | int64](n N) string { return fmt.Sprintf("%d,%03d", n/1000, n%1000) }
