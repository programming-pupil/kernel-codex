package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// shelf is what a server has in its cache: each request it read, for half an hour since it read
// that last, by the clock on the wall, on which the computer's sleep is time, too.
type shelf struct {
	t   *testing.T
	lid *lid
	mu  sync.Mutex
	has []*book
}

type book struct {
	model string
	text  []byte // the items, one after the other
	read  time.Time
	size  int
}

func (h *shelf) lookup(name string) models.Info {
	m := models.Info{Slug: name, ContextWindow: 150_000, EffectiveContextWindowPercent: 95, CompHash: "x"}
	switch name {
	case "b":
		m.ContextWindow = 60_000
	case "c":
		m.ContextWindow, m.CompHash = 90_000, "y"
	}
	return m
}

func textOfAll(items []codexapi.Item) []byte {
	var b bytes.Buffer
	for _, it := range items {
		it.Notes = nil
		j, err := json.Marshal(it)
		if err != nil {
			panic(err)
		}
		b.Write(j)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// longest is the longest request it has that text goes on from, for the model; nil: none.
func (h *shelf) longest(model string, text []byte) (found *book) {
	for _, k := range h.has {
		if k.model == model && h.lid.ago(k.read) < 30*time.Minute && bytes.HasPrefix(text, k.text) && (found == nil || len(k.text) > len(found.text)) {
			found = k
		}
	}
	return found
}

// ask has the server read p, and says how much of it was in its cache. old is what of it a request on
// the side is about.
func (h *shelf) ask(p model.Prompt, old []codexapi.Item, aside bool) (found int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	text := textOfAll(p.Input)
	size := int(tokencount.Items(p.Input) + tokencount.Tools(p.Tools))
	if k := h.longest(p.Model, text); k != nil {
		found, k.read = min(k.size, size), time.Now()
	}
	if aside {
		if all := int(tokencount.Items(old) + tokencount.Tools(p.Tools)); found < all {
			h.t.Errorf("a summary is asked for on the side, and of its %d tokens only %d are in the cache", all, found)
		}
	}
	h.has = append(h.has, &book{p.Model, text, time.Now(), size})
	return found
}

// found is r with what the server says it found of the request in its cache, and put there.
func found(r modeltest.Reply, had int) modeltest.Reply {
	if n := len(r.Events) - 1; n >= 0 {
		if _, ok := r.Events[n].(codexapi.Completed); ok {
			return r.Completing(func(c *codexapi.Completed) {
				c.Usage.InputTokensDetails.CachedTokens, c.Usage.InputTokensDetails.CacheWriteTokens = had, c.Usage.InputTokens-had
			})
		}
	}
	return r
}

// TestIdleWalk: a session goes on for many turns, and the user is away in between: for a minute,
// for half an hour, for a night, some of it with the lid closed. They stop turns, change the model,
// ask for a summary, open the session again. Some summaries fail, and the line may come near.
// Whatever comes of it,
//
//   - what is written while nobody is there is read from the cache: never is it paid for in full;
//   - one is, each time they are away, and none if they are back before;
//   - whoever is back in time goes on from the conversation, word for word;
//   - the conversation gives way to a summary only once the server has dropped it, or near the line;
//   - nothing that was said is lost, or there twice, and each summary is paid for (as in TestAheadWalk).
func TestIdleWalk(t *testing.T) {
	var looks, begun, ready, put, back, dropped, late atomic.Int64
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(48) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					r := rand.New(rand.NewPCG(seed, 105))
					l := &lid{}
					h := &shelf{t: t, lid: l}
					v := &scribe{t: t, r: rand.New(rand.NewPCG(seed, 1050)), fails: seed%3 == 1, shorten: seed%4 == 0, shelf: h}
					on, outputs := "a", filepath.Join(t.TempDir(), "tool_outputs")
					make := func() Config {
						cfg := config(v)
						cfg.ID = "019b4a2e-0000-7000-8000-000000000038" // the file's
						cfg.Engine.ModelName, cfg.Lookup, cfg.ago = on, v.lookup, l.ago
						cfg.Engine.RunTool = func(ctx context.Context, _ codexapi.Item) string {
							v.mu.Lock()
							defer v.mu.Unlock()
							n := v.r.IntN(20_000)
							if v.shorten {
								return lines(n)
							}
							return v.mark("output") + lines(n)
						}
						cfg.AutoCompact.Idle = compact.BeforeGone
						if seed%2 == 1 {
							cfg.AutoCompact.Ahead = compact.AheadPercent
						}
						if seed%5 == 0 {
							cfg.CompactBy = compact.ByServer
						}
						cfg.ShortenOutputs, cfg.OutputsDir = v.shorten, outputs
						return cfg
					}
					cfg := make()
					cfg.Rollout = newRollout(t, t.TempDir(), nil)
					path := cfg.Rollout.Path()
					s := Start(t.Context(), cfg)
					v.is(s)
					shut := func() {
						v.filed(t, s, path)
						if err := s.ShutdownAndWait(context.Background()); err != nil {
							t.Fatal(err)
						}
						v.mu.Lock()
						defer v.mu.Unlock()
						if v.flying > 0 || v.open > 0 {
							t.Errorf("the session is closed, and %d requests are under way, and %d ways to the side open", v.flying, v.open)
						}
						paid := 0
						for _, what := range paidFor(t, s.id, path) {
							if strings.HasPrefix(what, string(spend.Ahead)) || strings.HasPrefix(what, string(spend.Idle)) {
								paid++
							}
						}
						if paid != v.asides {
							t.Errorf("%d were sent on the side, and %d paid for", v.asides, paid)
						}
					}
					defer func() { shut() }()
					// gone is that the user is away.
					gone := func() {
						d := time.Duration(r.IntN(40)) * time.Minute
						if r.IntN(3) == 0 {
							d = time.Duration(r.IntN(12)) * time.Hour
						}
						n := 0
						for _, ev := range append(away(t, s, d/2), func() []Event {
							if r.IntN(3) == 0 {
								l.sleep(time.Duration(r.IntN(90)) * time.Minute)
							}
							return away(t, s, d-d/2)
						}()...) {
							te, _ := ev.Msg.(TurnEvent)
							switch e := te.Event.(type) {
							case engine.IdleLook:
								if looks.Add(1); e.Not == engine.TooLate {
									late.Add(1)
								}
							case engine.CompactingAhead:
								if !e.Idle {
									t.Error("one is begun near the line, and no turn runs")
								}
								begun.Add(1)
								n++
							case engine.AheadReady:
								ready.Add(1)
							case engine.AheadDropped:
								dropped.Add(1)
							case engine.Compacted, engine.Shortened:
								t.Errorf("the conversation is another when nobody was there: %q", happened([]Event{ev}))
							}
						}
						if n > 1 {
							t.Errorf("%d were begun in %v", n, d)
						}
					}
					turn := func(stop bool) {
						items := s.history.ForPrompt()
						cfg := s.cfg.Load()
						h.mu.Lock()
						was := textOfAll(items[:s.lastRead.items])
						hot := s.lastRead.items > 0 && h.longest(cfg.Engine.ModelName, was) != nil
						h.mu.Unlock()
						v.mu.Lock()
						m := v.mark("user")
						v.mu.Unlock()
						start, err := s.StartTurn(context.Background(), m)
						if err != nil {
							t.Fatal(err)
						}
						if stop {
							time.Sleep(time.Duration(r.IntN(5_000)) * time.Millisecond)
							submit(t, s, Interrupt{})
						}
						evs := toEnd(t, s, start.TurnID)
						if done := ended(evs); done.Err != nil && !stop {
							t.Errorf("%v: %q", done.Err, happened(evs))
						}
						asked := false
						for _, ev := range evs {
							te, _ := ev.Msg.(TurnEvent)
							switch e := te.Event.(type) {
							case engine.RequestSent:
								if !asked && hot && len(of[engine.Compacted](evs)) == 0 {
									back.Add(1)
									if !bytes.HasPrefix(textOfAll(e.Input), was) {
										t.Error("back in time, they go on from another conversation")
									}
								}
								asked = true
							case engine.Compacted:
								if e.Ahead == nil {
									break
								}
								if e.Ahead.Cold {
									if put.Add(1); hot && !asked {
										t.Errorf("a summary takes its place, for it was gone %v, and the server has it yet", e.Ahead.Away)
									}
								}
							case engine.AheadDropped:
								dropped.Add(1)
							}
						}
						v.keeps(t, s, path, evs, stop)
					}
					turn(false) // there is a file from here on
					for range 25 {
						switch r.IntN(12) {
						case 0:
							on = []string{"a", "b", "c"}[r.IntN(3)]
							switchTo(t, s, on)
						case 1:
							evs, _ := compactNow(t, s, "")
							v.keeps(t, s, path, evs, false)
						case 2:
							shut()
							s, _ = resume(t, path, make())
							v.is(s)
						}
						gone()
						turn(r.IntN(6) == 0)
					}
				})
			})
		}
	})
	t.Logf("%d looks, %d too late; %d begun, %d ready, %d put in, %d dropped; %d back in time", looks.Load(), late.Load(), begun.Load(), ready.Load(), put.Load(), dropped.Load(), back.Load())
	if begun.Load() < 100 || ready.Load() < 80 || put.Load() < 50 || dropped.Load() < 5 || back.Load() < 200 || late.Load() < 5 {
		t.Error("the walks go nowhere near")
	}
}
