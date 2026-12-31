package session

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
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

// moody is a server with five models, no two alike: how much they take, how their tools are
// written, what they read, of which family they are, how they may be asked. They vanish, and
// come back. It checks each request for what the model asked could not read, and writes down
// what it billed whom.
type moody struct {
	t      *testing.T
	mu     sync.Mutex
	r      *rand.Rand
	models map[string]models.Info
	takes  map[string]int64 // how much, if the catalog has that wrong
	gone   map[string]error
	billed map[string]int
	tried  map[string]int // how often one that is gone was asked for a summary, since it answered last
	heard  map[string]bool
	on     string // the model chosen
	asked  string // what the user said last: "" for nothing
	sums   int    // requests for a summary since a turn was answered
	most   int
	n      int           // replies
	refuse int           // requests that were too long
	last   *model.Prompt // the last request that was answered, of a turn; nil: the session was opened since
	wild   bool          // models vanish, and summaries go wrong
	seal   bool
	balky  bool // what it makes of a conversation may be nothing, or two things (Lesson 102)
}

const sealedFor = "sealed for "

func (s *moody) lookup(name string) models.Info { return s.models[name] }

func (s *moody) chance(n int) bool { return s.r.IntN(n) == 0 }

func (s *moody) answer(n int, p model.Prompt) modeltest.Reply {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, m := s.t, s.models[p.Model]
	sealing := modeltest.Triggered(p.Input) // Lesson 102
	summing := asksToSum(p) || sealing
	what := fmt.Sprintf("request %d, to %s", n, p.Model)
	if err := modeltest.PairingError(p.Input); err != nil {
		t.Errorf("%s: %v", what, err)
	}
	// It is written as this model reads it, and asks what this model may be asked.
	if p.ResponsesLite != m.UseResponsesLite {
		t.Errorf("%s: Responses Lite %v", what, p.ResponsesLite)
	}
	if p.AccessProgram != m.AvailableAccessPrograms.Daybreak() {
		t.Errorf("%s: under %q", what, p.AccessProgram)
	}
	custom := slices.ContainsFunc(p.Tools, func(tl codexapi.Tool) bool { return tl.Type == "custom" })
	if custom != (m.ApplyPatchToolType == models.ApplyPatchFreeform) {
		t.Errorf("%s: a custom tool: %v", what, custom)
	}
	last := "" // whose instructions it read last
	broken := false
	for _, it := range p.Input {
		text := textOf(it)
		if i := strings.LastIndex(text, "你是 "); i >= 0 && it.Role == "developer" {
			last, _, _ = strings.Cut(text[i+len("你是 "):], "。")
		}
		if it.Type == "configuration_update" && !m.SupportsReasoningEffortUpdates {
			t.Errorf("%s: it cannot read a change of effort", what)
		}
		if family, ok := strings.CutPrefix(it.EncryptedContent, sealedFor); ok {
			family, _, _ = strings.Cut(family, "\n")
			broken = broken || family != m.CompHash
		}
		for _, c := range it.Content {
			if c.Type == "input_image" && !slices.Contains(m.InputModalities, "image") {
				t.Errorf("%s: it sees no pictures", what)
			}
		}
	}
	if broken {
		t.Errorf("%s: a part of it is sealed for another family", what)
	}
	if !summing && last != p.Model {
		t.Errorf("%s: the instructions it has are %q's", what, last)
	}
	if !summing && s.asked != "" && !slices.ContainsFunc(p.Input, func(it codexapi.Item) bool { return textOf(it) == s.asked }) {
		t.Errorf("%s: %.30q is not in it: %q", what, s.asked, describeItems(p.Input))
	}
	if summing {
		s.sums++
		s.most = max(s.most, s.sums)
	}
	if err := s.gone[p.Model]; err != nil {
		if summing && s.heard[p.Model] && p.Model != s.on {
			if s.tried[p.Model]++; s.tried[p.Model] > 1 {
				t.Errorf("%s: it is gone, and was asked for a summary %d times", what, s.tried[p.Model])
			}
		}
		return modeltest.Fail(err)
	}
	// The request for a summary is the next one that the model which answered last would have
	// had: what it was asked with, the tools, and all that was said, from the start.
	if was := s.last; summing && was != nil && was.Model == p.Model && p.Model != s.on && !slices.ContainsFunc(p.Input, func(it codexapi.Item) bool {
		return strings.Contains(textOf(it)+it.Output, "left out of this request")
	}) && sealedIn(was.Input) == sealedIn(p.Input) { // else it is asked to sum up what was said (Lesson 103)
		if n := len(was.Input); len(p.Input) < n || asJSON(t, p.Input[:n]) != asJSON(t, was.Input) || was.Reasoning.Effort != p.Reasoning.Effort || asJSON(t, was.Tools) != asJSON(t, p.Tools) {
			t.Errorf("%s: it does not go on from the last one:\n%s at %v\nwas\n%s at %v", what, inShort(p.Input), p.Reasoning.Effort, inShort(was.Input), was.Reasoning.Effort)
		}
	}
	size := tokencount.Items(p.Input)
	if !p.Declared {
		size += tokencount.Tools(p.Tools)
	}
	if size > s.takes[p.Model] {
		s.refuse++
		if m.ContextWindow <= s.takes[p.Model] {
			t.Errorf("%s: %d tokens, and it takes %d, as the catalog says", what, size, s.takes[p.Model])
		}
		return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "Your input exceeds the context window of this model."})
	}
	s.billed[p.Model]++
	s.n++
	cost := func(reply modeltest.Reply) modeltest.Reply { return withUsage(reply, int(size)) }
	if sealing {
		if s.balky {
			if bad, reply := s.balks(n, p.Model); bad {
				return reply
			}
		}
		s.last = nil // it takes the place of all that was said, and may have to be summed up itself, for another family
		return cost(modeltest.Items(s.seals(n, m)))
	}
	if summing {
		if s.wild {
			switch s.r.IntN(10) {
			case 0:
				return cost(modeltest.Items())
			case 1:
				return cost(modeltest.Calls(modeltest.Call(fmt.Sprintf("call_s%d", n), "lookup", `{"q":"s"}`)))
			}
		}
		return cost(sums(int(size)))
	}
	s.sums, s.tried[p.Model], s.heard[p.Model] = 0, 0, true
	p.Input = slices.Clone(p.Input)
	s.last = &p
	var items []codexapi.Item
	if s.seal && len(s.gone) == 0 && s.chance(6) {
		items = append(items, codexapi.Item{Type: "compaction", ID: fmt.Sprintf("cmp_%d", n), EncryptedContent: sealedFor + m.CompHash})
	}
	if s.chance(3) {
		return cost(modeltest.Items(append(items, modeltest.Message("final_answer", "好。"+strings.Repeat("说明。", s.r.IntN(300))))...))
	}
	for i := range 1 + s.r.IntN(3) {
		items = append(items, modeltest.Call(fmt.Sprintf("call_%d_%d", n, i), "lookup", fmt.Sprintf(`{"q":"%d"}`, n)))
	}
	return cost(modeltest.Items(items...))
}

// inShort is items, one line each, the start of it.
func inShort(items []codexapi.Item) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "  %s %s %s %.40q\n", it.Type, it.Role, it.CallID, strings.ReplaceAll(textOf(it), "说明", "")+it.Output)
	}
	return b.String()
}

func newMoody(t *testing.T, r *rand.Rand) *moody {
	s := &moody{t: t, r: r, models: map[string]models.Info{}, takes: map[string]int64{}, gone: map[string]error{},
		billed: map[string]int{}, tried: map[string]int{}, heard: map[string]bool{}}
	s.wild, s.seal = !s.chance(4), s.chance(3)
	if s.seal {
		s.wild = false
	}
	for i := range 5 {
		name := string(rune('a' + i))
		m := models.Info{Slug: name, ContextWindow: 16_000 + 45_000*r.Int64N(2) + r.Int64N(20_000), EffectiveContextWindowPercent: 95,
			CompHash:                 fmt.Sprint("family ", r.IntN(2)),
			SupportedReasoningLevels: []models.ReasoningLevel{{Effort: "low"}, {Effort: "medium"}, {Effort: "high"}}[r.IntN(3):],
			InputModalities:          []string{"text", "image"}[:1+r.IntN(2)],
			UseResponsesLite:         r.IntN(2) == 0, SupportsReasoningEffortUpdates: r.IntN(2) == 0,
			AvailableAccessPrograms: &models.AccessPrograms{Cyber: [][]string{{codexapi.ProgramDaybreakBlue}, {codexapi.ProgramDaybreakRed}}[r.IntN(2)]},
		}
		m.DefaultReasoningLevel = m.SupportedReasoningLevels[0].Effort
		if r.IntN(2) == 0 {
			m.ApplyPatchToolType = models.ApplyPatchFreeform
		}
		s.takes[name] = m.ContextWindow
		if r.IntN(3) == 0 && !s.seal {
			m.ContextWindow += 80_000 // says the catalog
		}
		s.models[name] = m
	}
	return s
}

// TestHandoverWalk: a session goes from model to model as it likes, says things, is made
// short, warmed up, stopped, closed and opened again, while the server's models vanish and
// come back. Whatever comes of it,
//
//   - no request is more than its model takes, if the catalog has that right; each is
//     written as its model reads it, with its own instructions last, and asks nothing of it
//     that it does not know; what is sealed goes to nobody who cannot open it;
//   - no call is without its output, no output without its call;
//   - what the user said is in the request that is to answer it, and in the conversation
//     after, unless a summary took the place of so much that it has no room;
//   - the file has what the session has, and who answered last;
//   - each request is in the account under the model that was sent it;
//   - one that is gone is asked for a summary once, till it answers again;
//   - one that takes less than the catalog says is known for that once it answers;
//   - no more than two models are asked for one, a few times each;
//   - with everybody back, the session goes on.
func TestHandoverWalk(t *testing.T) {
	var w walked
	w.walks(t, compact.ByModel)
	if w.handedOver.Load() < 50 || w.handedOn.Load() < 5 || w.refused.Load() < 10 || w.sealedUp.Load() < 10 || w.learned.Load() < 3 {
		t.Errorf("handed over %d times, on %d, sealed %d, refused %d, learned %d: the walks go nowhere near", w.handedOver.Load(), w.handedOn.Load(), w.sealedUp.Load(), w.refused.Load(), w.learned.Load())
	}
}

// walked is what the walks came by.
type walked struct {
	handedOver, handedOn, refused, sealedUp, learned atomic.Int64
	made, instead                                    atomic.Int64 // by the server; Lesson 102
}

// walks are the walks of TestHandoverWalk, with the conversation made short by whom.
func (w *walked) walks(t *testing.T, by compact.By) {
	seeds := uint64(60)
	if by == compact.ByServer {
		seeds = 30 // under -race they take their time
	}
	t.Run("walks", func(t *testing.T) {
		for seed := range seeds {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewPCG(seed, 98))
				srv := newMoody(t, rand.New(rand.NewPCG(seed, 980)))
				if by == compact.ByServer { // what it made is no use to anybody once the model is gone
					srv.wild, srv.seal, srv.balky = false, false, r.IntN(2) == 0
				}
				names := []string{"a", "b", "c", "d", "e"}
				custom := codexapi.CustomTool("apply_patch", "", nil)
				make := func() Config {
					var warm warming
					warm.Model = modeltest.NewFunc(t, srv.answer)
					cfg := config(&warm)
					cfg.ID = "019b4a2e-0000-7000-8000-000000000038" // the file's
					cfg.Engine.ModelName, cfg.Lookup = "a", srv.lookup
					cfg.Engine.Tools = append(cfg.Engine.Tools, codexapi.Tool{Type: "function", Name: "apply_patch", Parameters: []byte(`{"type":"object","properties":{}}`), Freeform: &custom})
					cfg.Engine.RunTool = func(context.Context, codexapi.Item) string {
						srv.mu.Lock()
						defer srv.mu.Unlock()
						if by == compact.ByServer {
							return lines(srv.r.IntN(3_000)) // else it hardly ever fits, and the server is not asked
						}
						return lines(srv.r.IntN(9_000))
					}
					cfg.InstructionsNow = func(_ *Config, m models.Info) string { return "你是 " + m.Slug + "。" }
					cfg.Access = AccessPrograms{Auto: true, Daybreak: true, Provider: ProgramsEnabled}
					cfg.IncrementalTools = seed%2 == 0
					cfg.CompactBy = by
					return cfg
				}
				cfg := make()
				cfg.Rollout = newRollout(t, t.TempDir(), nil)
				path := cfg.Rollout.Path()
				s := Start(t.Context(), cfg)
				defer func() { _ = s.ShutdownAndWait(context.Background()) }()
				on := "a"
				var said []string
				stopped, cut, calm := false, false, 0 // cut: the last turn was stopped
				filed := func() {
					t.Helper()
					r, saved := fromFile(t, path)
					if saved != now(t, s) {
						t.Fatalf("the file has\n%s\nwant\n%s", saved, now(t, s))
					}
					if r.last.by != s.last.by {
						t.Errorf("last answered by %+v, by the file %+v", s.last.by, r.last.by)
					}
				}
				check := func(evs []Event) {
					t.Helper()
					took := false // less than the catalog has it, and another was asked to sum up
					for _, ev := range evs {
						te, _ := ev.Msg.(TurnEvent)
						switch e := te.Event.(type) {
						case engine.Compacting:
							if e.Why != engine.NoHandover {
								w.handedOver.Add(1)
							}
							if e.Why == engine.Sealed {
								w.sealedUp.Add(1)
							}
							took = took || e.Why == engine.TookLess
						case engine.HandedOn:
							w.handedOn.Add(1)
							if e.To != on || e.From == on {
								t.Errorf("on %s: handed on %+v", on, e)
							}
						case engine.NotByServer:
							w.instead.Add(1)
						case engine.Compacted:
							if e.Sealed != nil {
								w.made.Add(1)
							}
							if by == compact.ByServer && (e.Sealed == nil) == (e.Summary == "") {
								t.Errorf("made short by both, or by nobody: %+v", e)
							}
						}
					}
					if by == compact.ByServer {
						oneShort(t, s.history.ForPrompt())
					}
					if took && ended(evs).Err == nil {
						w.learned.Add(1)
						if now, was := s.Model().ResolvedContextWindow(), srv.models[on].ContextWindow; now >= was {
							t.Errorf("%s refused a request and answered a shorter one, and is still taken for %d", on, now)
						}
					}
					if !calmly(evs, cut, &calm) {
						filed()
					}
					if s.dropped == 0 {
						for _, text := range said {
							start, _, _ := strings.Cut(text, "说明") // the oldest that a summary leaves may be cut short
							if !slices.ContainsFunc(s.history.ForPrompt(), func(it codexapi.Item) bool { return strings.HasPrefix(textOf(it), start) }) {
								t.Errorf("%.30q is lost", text)
							}
						}
					}
				}
				turn := func(i int, stop bool) error {
					text := fmt.Sprintf("第 %d 件。%s", i, strings.Repeat("说明", r.IntN(300)))
					srv.mu.Lock()
					srv.on, srv.asked, srv.sums, srv.most = on, text, 0, 0
					srv.mu.Unlock()
					start, err := s.StartTurn(t.Context(), text)
					if err != nil {
						t.Fatal(err)
					}
					if cut = stop; stop {
						submit(t, s, Interrupt{})
						stopped = true
					}
					evs := toEnd(t, s, start.TurnID)
					end := ended(evs)
					var none *NoRoomError
					if alone := errors.As(end.Err, &none) && none.Alone; !alone && !stop {
						said = append(said, text)
					}
					check(evs)
					srv.mu.Lock()
					defer srv.mu.Unlock()
					srv.asked = ""
					if most := 2 * summaryTries * len(squeezes); srv.most > most {
						t.Errorf("asked for a summary %d times in a row: %q", srv.most, happened(evs))
					}
					return end.Err
				}
				fine := func(err error) bool { // what a turn may end with here
					var full *NoRoomError
					var ae *codexapi.APIError
					return err == nil || errors.As(err, &full) || errors.As(err, &ae) || strings.Contains(err.Error(), "is as it was") || strings.Contains(err.Error(), "does not help")
				}
				for i := range 24 {
					switch r.IntN(10) {
					case 0, 1, 2:
						on = names[r.IntN(len(names))]
						switchTo(t, s, on)
					case 3:
						if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value(srv.models[on].SupportedReasoningLevels[0].Effort)}); err != nil {
							t.Fatal(err)
						}
					case 4:
						srv.mu.Lock()
						name := names[r.IntN(len(names))]
						if r.IntN(3) > 0 {
							name = on // it was just there
						}
						if srv.wild && srv.gone[name] == nil {
							srv.gone[name] = notThere(name)
						} else {
							delete(srv.gone, name)
						}
						srv.mu.Unlock()
						if name == on {
							on = names[r.IntN(len(names))]
							switchTo(t, s, on)
						}
					case 5:
						submit(t, s, Prewarm{})
						continue
					case 6:
						srv.mu.Lock()
						srv.on = on
						srv.mu.Unlock()
						keep := ""
						if by == compact.ByServer && r.IntN(4) == 0 {
							keep = "端口号"
						}
						evs, done := compactNow(t, s, keep)
						if !fine(done.Err) && !errors.Is(done.Err, ErrNothingToCompact) {
							t.Fatal(done.Err)
						}
						check(evs)
						continue
					case 7:
						if len(said) == 0 {
							continue // no file yet
						}
						filed()
						if err := s.ShutdownAndWait(t.Context()); err != nil {
							t.Fatal(err)
						}
						srv.mu.Lock()
						clear(srv.tried) // a session that starts has heard of nothing
						srv.last = nil   // nor of the effort that was pinned
						srv.mu.Unlock()
						cfg := make()
						if on = names[r.IntN(len(names))]; r.IntN(2) == 0 {
							on = s.cfg.Load().Settings().Model
						}
						cfg.Engine.ModelName = on
						s, _ = resume(t, path, cfg)
					}
					if err := turn(i, r.IntN(12) == 0); !fine(err) {
						t.Fatal(err)
					}
				}
				srv.mu.Lock()
				clear(srv.gone)
				srv.wild = false
				srv.mu.Unlock()
				for i := range 3 {
					if err := turn(100+i, false); err == nil {
						break
					} else if i == 2 {
						t.Errorf("everybody is back, and the session does not go on: %v", err)
					}
				}
				filed()
				srv.mu.Lock()
				defer srv.mu.Unlock()
				w.refused.Add(int64(srv.refuse))
				billed := map[string]int{}
				for k, n := range s.Spent().Kinds {
					billed[k.Model] += n.Requests
				}
				if !stopped && fmt.Sprint(billed) != fmt.Sprint(srv.billed) {
					t.Errorf("billed %v, and the account has %v", srv.billed, billed)
				}
			})
		}
	})
}
