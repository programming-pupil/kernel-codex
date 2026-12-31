package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// vaults is a server that locks what only it is to read: what a model thought, what it made of
// a conversation. The key is that of the user's organization, which may be another tomorrow, or
// one of two, by turns. What it made is for the models of one family, which not every model says
// that it is of. It checks each request, for what is known not to open is not to be sent, and
// what was refused is not to be sent again.
type vaults struct {
	t      *testing.T
	mu     sync.Mutex
	r      *rand.Rand
	models map[string]models.Info
	family map[string]string // the truth of it, whatever the catalog says
	key    string
	keys   []string // by turns, if there are more than one
	plain  bool     // it is asked through an API that has no place for any of it
	gone   map[string]error
	marks  []string     // of all that was said
	reads  model.Prompt // the last request for a summary in words
	n      int
}

func (v *vaults) mark(kind string) string {
	v.n++
	m := fmt.Sprintf("[%s %d]", kind, v.n)
	v.marks = append(v.marks, m)
	return m
}

// visit is a session, from when it was opened.
type visit struct {
	no map[string]bool // what was refused, by model and what is in it
	// deaf: a turn was stopped. What the server said at that moment, or says to a request that
	// was left behind, the session may not hear, and be told again.
	deaf bool
}

func (v *vaults) lookup(name string) models.Info { return v.models[name] }

func (v *vaults) answer(at *visit, n int, p model.Prompt) modeltest.Reply {
	v.mu.Lock()
	defer v.mu.Unlock()
	what := fmt.Sprintf("request %d, to %s", n, p.Model)
	if err := modeltest.PairingError(p.Input); err != nil {
		v.t.Errorf("%s: %v", what, err)
	}
	if len(v.keys) > 0 {
		v.key = v.keys[v.r.IntN(len(v.keys))]
	}
	for _, it := range p.Input {
		lock := it.EncryptedContent
		if lock == "" {
			continue
		}
		key, rest, _ := strings.Cut(lock, "|")
		hash, rest, _ := strings.Cut(rest, "|")
		family, _, _ := strings.Cut(rest, "|")
		if v.plain {
			v.t.Errorf("%s: there is no place for a %s in it", what, it.Type)
		}
		if m := v.models[p.Model]; it.IsSealed() && hash != "" && m.CompHash != "" && hash != m.CompHash {
			v.t.Errorf("%s: it was known that it cannot open %.30q", what, lock)
		}
		who := it.Type + " " + lock
		if it.IsSealed() {
			who = p.Model + " " + who
		}
		if at.no[who] && !at.deaf {
			v.t.Errorf("%s: it was sent %.30q again", what, lock)
		}
		if it.IsSealed() && key == v.key && family != v.family[p.Model] {
			at.no[who] = true
			return modeltest.Fail(incompatible())
		}
		if key != v.key {
			// All the thoughts in it are not to come again, whoever is asked.
			for _, it := range p.Input {
				if isSealedThought(it) && !p.Input[slices.IndexFunc(p.Input, func(i codexapi.Item) bool { return i.EncryptedContent == lock })].IsSealed() {
					at.no[it.Type+" "+it.EncryptedContent] = true
				}
			}
			at.no[who] = true
			return modeltest.Fail(notVerified(it.ID))
		}
	}
	if err := v.gone[p.Model]; err != nil {
		return modeltest.Fail(err)
	}
	size := tokencount.Items(p.Input) + tokencount.Tools(p.Tools)
	cost := func(items ...codexapi.Item) modeltest.Reply { return withUsage(modeltest.Items(items...), int(size)) }
	lock := func(kind, id string, chars int) codexapi.Item {
		return codexapi.Item{Type: kind, ID: id, EncryptedContent: strings.Join([]string{v.key, v.models[p.Model].CompHash, v.family[p.Model], id, strings.Repeat("A", chars)}, "|")}
	}
	id := fmt.Sprint(v.n, "x", n)
	if modeltest.Triggered(p.Input) {
		return cost(lock("compaction", "cmp_"+id, 2_000))
	}
	if asksToSum(p) {
		v.reads = p
		return cost(modeltest.Message("final_answer", aSummary))
	}
	var items []codexapi.Item
	if !v.plain {
		if v.r.IntN(14) == 0 {
			items = append(items, lock("compaction", "cmp_i"+id, 2_000)) // unasked, in the middle of a reply
		}
		items = append(items, lock("reasoning", "rs_"+id, 200))
	}
	if v.r.IntN(2) == 0 {
		return cost(append(items, modeltest.Message("final_answer", v.mark("answer")+strings.Repeat("说明。", v.r.IntN(400))))...)
	}
	return cost(append(items, modeltest.Call("call_"+id, "lookup", fmt.Sprintf(`{"q":%q}`, v.mark("call"))))...)
}

// TestUnopenedWalk: a session goes from model to model, is made short by the server or by the
// model, is closed and opened again with another key, at another provider, through another API,
// while thoughts and what the server made pile up in it, for whoever made them only. Models
// vanish and come back; turns are stopped. Whatever comes of it,
//
//   - what is known not to open is not sent, and what was refused once is not sent again, while
//     the session is open;
//   - with nobody gone, and nobody stopping it, every turn gets its answer: whatever the session
//     has in it, there is a way on;
//   - a turn that fails leaves the conversation as it was, and the user's words after it;
//   - the file only grows, and has what the session has;
//   - a summary of what was said is of all that was said;
//   - what the user said stays, word for word; each call has its output, and no output is alone.
func TestUnopenedWalk(t *testing.T) {
	var again, refused, thoughts, other, failed atomic.Int64
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(80) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewPCG(seed, 103))
				v := &vaults{t: t, r: rand.New(rand.NewPCG(seed, 1030)), models: map[string]models.Info{}, family: map[string]string{}, key: "k0", gone: map[string]error{}}
				names := []string{"a", "b", "c", "d", "e"}
				for i, name := range names {
					v.family[name] = fmt.Sprint("f", r.IntN(3))
					m := models.Info{Slug: name, ContextWindow: []int64{200_000, 60_000, 20_000}[r.IntN(3)], EffectiveContextWindowPercent: 95}
					if i == 0 || r.IntN(3) > 0 {
						m.CompHash = v.family[name]
					}
					v.models[name] = m
				}
				wild := seed%2 == 1 // else every turn is to succeed
				provider, on := "openai", "a"
				var at *visit
				make := func() Config {
					here := &visit{no: map[string]bool{}}
					at = here
					cfg := config(modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply { return v.answer(here, n, p) }))
					cfg.ID = "019b4a2e-0000-7000-8000-000000000038" // the file's
					cfg.Engine.ModelName, cfg.Lookup, cfg.Provider = on, v.lookup, provider
					cfg.Engine.RunTool = func(ctx context.Context, _ codexapi.Item) string {
						v.mu.Lock()
						defer v.mu.Unlock()
						if ctx.Err() != nil {
							return "" // the turn was stopped, and went on without it: nobody said this
						}
						return v.mark("output") + lines(v.r.IntN(5_000))
					}
					if cfg.CompactBy = compact.ByServer; r.IntN(4) == 0 {
						cfg.CompactBy = compact.ByModel
					}
					if v.plain = r.IntN(8) == 0; v.plain {
						cfg.CompactBy, cfg.Engine.Model = compact.ByModel, plainAPI{cfg.Engine.Model}
					}
					if provider != "openai" {
						cfg.NoCompaction, cfg.CompactBy = true, compact.ByModel
					}
					return cfg
				}
				cfg := make()
				cfg.Rollout = newRollout(t, t.TempDir(), nil)
				path := cfg.Rollout.Path()
				s := Start(t.Context(), cfg)
				defer func() { _ = s.ShutdownAndWait(context.Background()) }()
				var file []byte
				var said []string
				check := func(evs []Event, before string, stopped bool) {
					t.Helper()
					shut, cut, made := 0, false, false
					var of engine.Source
					for _, ev := range evs {
						te, _ := ev.Msg.(TurnEvent)
						switch e := te.Event.(type) {
						case engine.Compacting:
							if e.Unopened != nil {
								again.Add(1)
								if e.Unopened.Said != nil {
									refused.Add(1)
								}
								if e.By != "" {
									other.Add(1)
								}
							}
						case engine.HandedOn:
							if e.Sealed || e.Of != engine.FromHistory {
								other.Add(1)
							}
						case engine.SummaryCut:
							cut = true
						case engine.ThoughtsLeftOut:
							thoughts.Add(1)
							shut++
						case engine.Compacted:
							made, of = true, e.Of
						}
					}
					if shut > 2 {
						t.Errorf("thoughts were refused %d times in one turn", shut)
					}
					b, err := os.ReadFile(path)
					if err != nil || !bytes.HasPrefix(b, file) {
						t.Fatalf("the file is not what it was and more: %v", err)
					}
					file = b
					if stopped { // what came in as it was, the session may not have heard
						v.mu.Lock()
						v.marks = slices.DeleteFunc(v.marks, func(m string) bool { return !bytes.Contains(b, []byte(m)) })
						v.mu.Unlock()
					}
					now := now(t, s)
					if r, saved := fromFile(t, path); saved != now || (r.sealedBy == nil) != (s.sealedBy == nil) {
						t.Fatalf("the file has\n%.3000s\nwant\n%.3000s", saved, now)
					}
					end := ended(evs)
					if end.Err != nil {
						failed.Add(1)
					}
					if !made && !strings.HasPrefix(now, strings.TrimSuffix(before, "]")) {
						t.Errorf("nothing took its place, and it is another:\n%.2000s\nwas\n%.2000s", now, before)
					}
					var full *NoRoomError
					if !wild && !stopped && end.Err != nil && !errors.As(end.Err, &full) && !errors.Is(end.Err, ErrNothingToCompact) && !errors.Is(end.Err, ErrNotShorter) {
						t.Fatalf("everybody is there, and: %v\n%q", end.Err, happened(evs))
					}
					if _, shut := model.AsUnreadable(end.Err); shut && !errors.As(end.Err, new(*codexapi.APIError)) {
						t.Errorf("%v", end.Err)
					}
					if of == engine.FromSaid && !cut {
						text := inShortAll(v.reads.Input)
						for _, m := range v.marks {
							if !strings.Contains(text, m) && !strings.Contains(now, m) && !stopped {
								t.Errorf("the summary is of all that was said, and has nothing of %s", m)
								break
							}
						}
					}
					if s.dropped == 0 {
						for _, m := range said {
							if !strings.Contains(now, m) {
								t.Errorf("%s is lost", m)
							}
						}
					}
				}
				turn := func(stop bool) {
					before := now(t, s)
					v.mu.Lock()
					m := v.mark("user")
					v.mu.Unlock()
					start, err := s.StartTurn(t.Context(), m)
					if err != nil {
						t.Fatal(err)
					}
					if stop {
						v.mu.Lock()
						at.deaf = true
						v.mu.Unlock()
						submit(t, s, Interrupt{})
					} else {
						said = append(said, m)
					}
					check(toEnd(t, s, start.TurnID), before, stop)
				}
				for range 20 {
					switch r.IntN(9) {
					case 0, 1:
						on = names[r.IntN(len(names))]
						switchTo(t, s, on)
					case 2:
						before := now(t, s)
						evs, _ := compactNow(t, s, "")
						check(evs, before, false)
						continue
					case 3:
						submit(t, s, Prewarm{})
						continue
					case 4:
						if wild {
							v.mu.Lock()
							if name := names[r.IntN(len(names))]; v.gone[name] == nil {
								v.gone[name] = notThere(name)
							} else {
								delete(v.gone, name)
							}
							v.mu.Unlock()
						}
					case 5, 6: // closed, and opened again
						if len(said) == 0 {
							continue // no file yet
						}
						if err := s.ShutdownAndWait(t.Context()); err != nil {
							t.Fatal(err)
						}
						v.keys = nil
						switch r.IntN(6) {
						case 0, 1:
							v.key = fmt.Sprint("k", r.IntN(3))
						case 2:
							v.keys = []string{"k1", "k2"} // by turns
						case 3:
							provider = []string{"openai", "corp"}[r.IntN(2)]
							v.key = "k-" + provider
						}
						if r.IntN(2) == 0 {
							on = names[r.IntN(len(names))]
						}
						cfg := make()
						s, _ = resume(t, path, cfg)
					}
					turn(r.IntN(12) == 0)
				}
				v.mu.Lock()
				clear(v.gone)
				v.mu.Unlock()
				wild = false
				turn(false)
			})
		}
	})
	if again.Load() < 60 || refused.Load() < 30 || thoughts.Load() < 80 || other.Load() < 3 || failed.Load() < 50 {
		t.Errorf("made again %d times, %d of them for the server said so, %d by another, thoughts left out %d times, %d turns failed: the walks go nowhere near", again.Load(), refused.Load(), other.Load(), thoughts.Load(), failed.Load())
	}
	t.Logf("made again %d times, %d of them for the server said so, %d by another, thoughts left out %d times, %d turns failed", again.Load(), refused.Load(), other.Load(), thoughts.Load(), failed.Load())
}

// inShortAll is all the text there is in items.
func inShortAll(items []codexapi.Item) string {
	var b strings.Builder
	for _, it := range items {
		b.WriteString(it.Arguments + it.Output)
		for _, c := range it.Content {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}
