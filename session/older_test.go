package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 101: what tools returned long ago gives way to a few lines.

// looksUp has the model call lookup, one time after the other, as often as the user says
// ("12"), and answer then, or once it has a summary of what it did.
func looksUp(n int, p model.Prompt) modeltest.Reply {
	times, done := 0, 0
	for _, it := range slices.Backward(p.Input) {
		if k, _ := fragment.KindOf(it); k == fragment.ConversationSummary {
			break
		}
		if it.IsToolOutput() {
			done++
		}
		if userinput.ByUser(it) {
			times, _ = strconv.Atoi(textOf(it))
			break
		}
	}
	r := modeltest.Answer("好了。")
	if done < times {
		r = modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", fmt.Sprintf(`{"q":"%d"}`, n)))
	}
	return weighed(p, r)
}

// page is what lookup returns for q, of about 1,000 tokens: no two are the same.
func page(q string) string {
	return "页 " + q + "\n" + strings.Repeat("2031-05-06T07:00:00 a.go:12: a\n", 60) + "完 " + q
}

// archive is a session whose tool returns pages, with a folder to put them in; reply is its
// model, looksUp if nil.
func archive(t *testing.T, reply func(int, model.Prompt) modeltest.Reply, change ...func(*Config)) (s *Session, m *modeltest.Model, path string) {
	t.Helper()
	if reply == nil {
		reply = looksUp
	}
	m = modeltest.NewFunc(t, reply)
	cfg := config(m)
	cfg.ShortenOutputs, cfg.OutputsDir = true, filepath.Join(t.TempDir(), "tool_outputs")
	cfg.Engine.Tools = append(cfg.Engine.Tools, tools.ExecCommand().Spec())
	cfg.Engine.RunTool = func(_ context.Context, call codexapi.Item) string {
		var args struct{ Q string }
		_ = json.Unmarshal([]byte(call.Arguments), &args)
		return page(args.Q)
	}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path = cfg.Rollout.Path()
	for _, c := range change {
		c(&cfg)
	}
	s = Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	return s, m, path
}

// whole is what it, a result made short, said: the file it names has that.
func whole(t *testing.T, it codexapi.Item) string {
	t.Helper()
	said := spill.Notes(it.Output)
	if len(said) == 0 {
		t.Fatalf("it says of no file: %q", it.Output)
	}
	b, err := os.ReadFile(said[len(said)-1].Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// shortIn counts what is short in items, and what is whole.
func shortIn(items []codexapi.Item) (short, long int) {
	for _, it := range items {
		if it.IsToolOutput() {
			if shorten.Done(it.Result().String()) {
				short++
			} else {
				long++
			}
		}
	}
	return short, long
}

// TestShortened: a turn of thirty requests. Each only adds to the one before, but for the
// few times that what is old was made short: all of it then, and nothing else. What the last
// three replies asked for is whole. Each short one says where all of it is, and it is there.
// It is said so once for each time; and what the next request has is what the server counts.
func TestShortened(t *testing.T) {
	s, m, path := archive(t, nil)
	evs := hears(t, s, "30")
	if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好了。" {
		t.Fatalf("the turn: %+v", done)
	}
	ps := m.Prompts()
	times := 0
	for n := 1; n < len(ps); n++ {
		was, is := ps[n-1].Input, ps[n].Input
		if err := modeltest.PairingError(is); err != nil {
			t.Fatal(err)
		}
		changed := 0
		for i := range was {
			if promptcache.SameItem(was[i], is[i]) {
				continue
			}
			changed++
			if !is[i].IsToolOutput() || is[i].CallID != was[i].CallID || whole(t, is[i]) != was[i].Output || i < 2 {
				t.Errorf("request %d: item %d was %.60q, and is %q", n+1, i, was[i].Output, is[i].Output)
			}
		}
		if changed == 0 {
			continue
		}
		times++
		if short, long := shortIn(is); long != 3 || changed > short {
			t.Errorf("request %d: %d results are short, %d of them since, and %d whole, want 3", n+1, short, changed, long)
		}
	}
	told := of[engine.Shortened](evs)
	if times < 2 || times > 3 || len(told) != times {
		t.Errorf("made short %d times, and told of %+v", times, told)
	}
	all := 0
	for _, ev := range told {
		all += ev.Outputs
		if ev.Why != shorten.Paid || ev.Dir != s.outputs.Dir() || ev.Pictures != 0 || ev.After.Total() >= ev.Before.Total()-1_000*int64(ev.Outputs)/2 {
			t.Errorf("told %+v", ev)
		}
	}
	if short, _ := shortIn(ps[len(ps)-1].Input); short != all || short < 10 {
		t.Errorf("%d results are short, and it was told of %d", short, all)
	}
	for _, ev := range of[engine.RequestSent](evs) {
		n := tokencount.Items(ev.Input) + tokencount.Tools(ps[0].Tools)
		if got := ev.Context.Total(); got < n*95/100 || got > n*105/100 {
			t.Errorf("request %d is said to have %d tokens, and has %d", ev.N, got, n)
		}
	}
	if r, saved := fromFile(t, path); saved != now(t, s) || r.last.tokens != s.last.tokens || r.last.items != s.last.items || r.skipped != 0 {
		t.Errorf("the file has another conversation:\n%s\nwant\n%s", saved, now(t, s))
	}
}

// TestShortenedNot: nothing is made short if it is off, if nothing is saved, if the model
// has no tool to read a file with, or if the folder cannot be written: then the turn goes on
// with all of it, and does not try again and again.
func TestShortenedNot(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"off":           func(c *Config) { c.ShortenOutputs = false },
		"nothing saved": func(c *Config) { c.OutputsDir = "" },
		"no reader":     func(c *Config) { c.Engine.Tools = c.Engine.Tools[:1] },
		"no folder": func(c *Config) {
			c.OutputsDir = filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(c.OutputsDir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"no room": func(c *Config) { c.OutputLimits = spill.Limits{Output: 100} },
	} {
		t.Run(name, func(t *testing.T) {
			s, m, _ := archive(t, nil, change)
			evs := hears(t, s, "20")
			if done := ended(evs); done.Err != nil || len(m.Prompts()) != 21 {
				t.Fatalf("%d requests, %+v", len(m.Prompts()), done)
			}
			if short, _ := shortIn(s.history.ForPrompt()); short != 0 || len(of[engine.Shortened](evs)) != 0 {
				t.Errorf("%d results are short", short)
			}
		})
	}
}

// TestShortenedSome: there is room for a few of them only. Those go; the others stay, for
// they would be gone.
func TestShortenedSome(t *testing.T) {
	s, _, _ := archive(t, nil, func(c *Config) { c.OutputLimits = spill.Limits{Session: 5_000} })
	evs := hears(t, s, "20")
	short, long := shortIn(s.history.ForPrompt())
	if told := of[engine.Shortened](evs); short != 2 || long != 18 || len(told) != 1 || told[0].Outputs != 2 {
		t.Errorf("%d are short, %d not; told %+v", short, long, told)
	}
}

// TestShortenedCold: the user comes back. Within half an hour the server has the
// conversation still, and it stays as it is; after that, what is old goes at once, before
// the first request. So it does in a session resumed from its file.
func TestShortenedCold(t *testing.T) {
	for _, tt := range []struct {
		away    time.Duration
		ttl     string
		resumed bool
		want    int
	}{
		{29 * time.Minute, "", false, 0},
		{30 * time.Minute, "", false, 2},
		{29 * time.Minute, "", true, 0},
		{10 * time.Hour, "", true, 2},
		{10 * time.Hour, promptcache.TTL12h, true, 0},
	} {
		t.Run(fmt.Sprint(tt.away, tt.ttl, tt.resumed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				keep := func(c *Config) { c.Engine.CacheTTL = tt.ttl }
				s, m, path := archive(t, nil, keep)
				hears(t, s, "4") // and the answer: the first two are old
				if short, _ := shortIn(s.history.ForPrompt()); short != 0 {
					t.Fatalf("%d are short before", short)
				}
				time.Sleep(tt.away)
				if tt.resumed {
					r, _ := fromFile(t, path)
					if err := s.ShutdownAndWait(t.Context()); err != nil {
						t.Fatal(err)
					}
					s, m, _ = archive(t, nil, keep, func(c *Config) { c.Restored = r })
				}
				sent := len(m.Prompts())
				evs := hears(t, s, "0")
				if short, long := shortIn(m.Prompts()[sent].Input); short != tt.want || long != 4-tt.want {
					t.Errorf("%d are short in the next request, %d not, want %d", short, long, tt.want)
				}
				if told := of[engine.Shortened](evs); tt.want > 0 && (len(told) != 1 || told[0].Why != shorten.Cold) || tt.want == 0 && len(told) != 0 {
					t.Errorf("told %+v", told)
				}
			})
		})
	}
}

// TestShortenedForOtherTools: the server reads the tools first, so with others beside the
// conversation it has nothing of it, and what is old goes for nothing. Told of in the
// conversation (Lesson 85), they come at its end, and it stays as it is. A session resumed
// does not know which tools there were, and does not guess.
func TestShortenedForOtherTools(t *testing.T) {
	for _, tt := range []struct {
		name                       string
		declared, resumed, replace bool
		want                       int
	}{{"others", false, false, true, 2}, {"the same", false, false, false, 0}, {"told of in the conversation", true, false, true, 0}, {"resumed", false, true, true, 0}} {
		t.Run(tt.name, func(t *testing.T) {
			change := func(c *Config) {
				c.IncrementalTools = tt.declared
				c.Lookup = func(name string) models.Info {
					return models.Info{Slug: name, ContextWindow: 100_000, EffectiveContextWindowPercent: 95, UseResponsesLite: tt.declared}
				}
			}
			s, m, path := archive(t, nil, change)
			hears(t, s, "4")
			if tt.resumed {
				r, _ := fromFile(t, path)
				if err := s.ShutdownAndWait(t.Context()); err != nil {
					t.Fatal(err)
				}
				s, m, _ = archive(t, nil, change, func(c *Config) { c.Restored = r })
			}
			if tt.replace {
				replace(t, s, hostTools(t, atTill("order:Shows"), ownTool("lookup", "Looks up"), tools.ExecCommand()))
			}
			sent := len(m.Prompts())
			evs := hears(t, s, "0")
			if short, _ := shortIn(m.Prompts()[sent].Input); short != tt.want {
				t.Errorf("%d are short, want %d; told %+v", short, tt.want, of[engine.Shortened](evs))
			}
		})
	}
}

// inPlace is archive at a place, the model big first.
func inPlace(t *testing.T, pl *place, change ...func(*Config)) (*Session, string) {
	pl.reply = looksUp
	s, _, path := archive(t, pl.answer, append([]func(*Config){func(c *Config) {
		c.Engine.ModelName, c.Lookup = "big", pl.lookup
	}}, change...)...)
	return s, path
}

// TestShortenedForAnother: another model has nothing of the conversation in its cache, so
// what is old goes for nothing. If the conversation was too long for it, and is not any
// more, nobody has to sum it up; if it is still, or has a part that only the one before can
// read, that one does, and reads all of it.
func TestShortenedForAnother(t *testing.T) {
	for _, tt := range []struct {
		name  string
		small int64
		off   bool // auto_compaction
		want  []string
		why   shorten.Why
	}{
		{"it fits", 100_000, false, []string{"small turn"}, shorten.Cold},
		{"it fits now", 12_000, false, []string{"small turn"}, shorten.Full},
		{"it fits now, and nobody would have made it short", 12_000, true, []string{"small turn"}, shorten.Cold},
		// Each short one has the path of its file in it, so where it begins to fit depends on
		// how long TMPDIR is: at 5,400 with 7 characters, on Linux, at 5,800 with 114.
		{"it does not", 4_500, false, []string{"big summary", "small turn"}, ""},
		{"it fits, and cannot be read", 0, false, []string{"big summary", "huge turn"}, ""}, // TestSealed
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl, to := town(), "small"
			s, _ := inPlace(t, pl, func(c *Config) { c.AutoCompact.Off = tt.off })
			if pl.windows[to] = tt.small; tt.small == 0 {
				to = "huge"
				s.history.Record(codexapi.Item{Type: "compaction", ID: "cmp_1", EncryptedContent: "gAAA"})
			}
			hears(t, s, "10")
			before := s.history.ForPrompt()
			short, _ := shortIn(before)
			switchTo(t, s, to)
			n := len(pl.asked)
			evs := hears(t, s, "0")
			if done := ended(evs); done.Err != nil || !slices.Equal(pl.asked[n:], tt.want) {
				t.Fatalf("asked %q, want %q; %v", pl.asked[n:], tt.want, done.Err)
			}
			told := of[engine.Shortened](evs)
			if tt.why == "" {
				if len(told) != 0 || !isPrefix(before, pl.prompts[n].Input) {
					t.Errorf("the one before does not read what it knows; told %+v", told)
				}
				return
			}
			if now, long := shortIn(pl.prompts[n].Input); len(told) != 1 || told[0].Why != tt.why || now <= short || long != 2 {
				t.Errorf("%d are short, %d were, %d are whole; told %+v", now, short, long, told)
			}
		})
	}
}

// isPrefix says whether items start with all of before, as they are sent.
func isPrefix(before, items []codexapi.Item) bool {
	i := slices.IndexFunc(items, func(it codexapi.Item) bool { return promptcache.SameItem(it, before[0]) })
	return i >= 0 && len(items)-i >= len(before) && slices.EqualFunc(before, items[i:i+len(before)], promptcache.SameItem)
}

// TestShortenedAtTheLine: at the line, a summary is asked for only if what is old is not
// enough. Then it is written from all there was.
func TestShortenedAtTheLine(t *testing.T) {
	for _, tt := range []struct {
		name string
		line int64
		want bool // a summary
	}{{"enough", 7_500, false}, {"not enough", 4_000, true}} {
		t.Run(tt.name, func(t *testing.T) {
			pl := town()
			s, path := inPlace(t, pl, func(c *Config) {
				c.Lookup = func(name string) models.Info {
					m := pl.lookup(name)
					m.AutoCompactTokenLimit = tt.line
					return m
				}
			})
			evs := hears(t, s, "8")
			if done := ended(evs); done.Err != nil {
				t.Fatal(done.Err)
			}
			at := slices.Index(pl.asked, "big summary")
			told := of[engine.Shortened](evs)
			if (at >= 0) != tt.want || !tt.want && !slices.ContainsFunc(told, func(ev engine.Shortened) bool { return ev.Why == shorten.Full }) {
				t.Fatalf("asked %q, told %+v", pl.asked, told)
			}
			if at >= 0 && !isPrefix(pl.prompts[at-1].Input, pl.prompts[at].Input) {
				t.Error("the request for the summary does not go on from the one before")
			}
			for _, ev := range told {
				if ev.Why == shorten.Full && ev.After.Total() > tt.line*8/10 {
					t.Errorf("it comes to %d tokens, right under the line", ev.After.Total())
				}
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Errorf("the file has another conversation:\n%s\nwant\n%s", saved, now(t, s))
			}
		})
	}
}

// TestShortenedRefused: the server says that it is too long, which nobody knew. What is old
// goes, and the request goes out again, without a summary; and it is known from then on how
// much the server takes.
func TestShortenedRefused(t *testing.T) {
	pl := town()
	s, _ := inPlace(t, pl)
	hears(t, s, "4")
	pl.windows["big"] = 5_000
	s.cfg.Load().Lookup = func(name string) models.Info {
		return models.Info{Slug: name, ContextWindow: 100_000, EffectiveContextWindowPercent: 95}
	}
	n := len(pl.asked)
	evs := hears(t, s, "0")
	if want := []string{"big turn too long", "big turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked[n:], want) {
		t.Fatalf("asked %q, want %q; %v", pl.asked[n:], want, ended(evs).Err)
	}
	if told := of[engine.Shortened](evs); len(told) != 1 || told[0].Why != shorten.Full {
		t.Errorf("told %+v", told)
	}
	if w := s.Model().ContextWindow; w >= 100_000 || w > 6_000 {
		t.Errorf("the window is still said to be %d", w)
	}
}

// TestShortenedNoRoom: what there is no room for is not counted. It would seem to be time
// before each request, and whatever else is old by then, a picture say, would go by itself.
func TestShortenedNoRoom(t *testing.T) {
	for _, tt := range []struct {
		limits spill.Limits
		want   int
	}{{spill.Limits{}, 6}, {spill.Limits{Output: 100}, 0}} {
		s, _, _ := archive(t, nil, func(c *Config) { c.ShortenOutputs, c.OutputLimits = false, tt.limits })
		hears(t, s, "8")
		cfg := *s.cfg.Load()
		cfg.ShortenOutputs = true
		o, ok := s.older(&cfg, s.saving(&cfg), s.history.ForPrompt())
		if p := o.look(); !ok || len(p.Old) != tt.want {
			t.Errorf("room for %+v: %d are old, want %d", tt.limits, len(p.Old), tt.want)
		}
	}
}

// TestShortenedLater: when no file can be made, the turn does not try again before each
// request. The next one does.
func TestShortenedLater(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, _ := archive(t, func(n int, p model.Prompt) modeltest.Reply {
		if n == 16 {
			if err := os.Remove(blocked); err != nil {
				t.Error(err)
			}
		}
		return looksUp(n, p)
	}, func(c *Config) { c.OutputsDir = blocked })
	if told := of[engine.Shortened](hears(t, s, "20")); len(told) != 0 {
		t.Errorf("told %+v", told)
	}
	if told := of[engine.Shortened](hears(t, s, "1")); len(told) != 1 || told[0].Outputs < 15 {
		t.Errorf("the next turn: told %+v", told)
	}
}

// TestAsCounted: what the results have less is a guess, and is taken off by as much as the
// server counts of such a guess.
func TestAsCounted(t *testing.T) {
	items := []codexapi.Item{codexapi.UserMessage("一"), codexapi.FunctionCallOutput("c1", page("1"))}
	guess := estimate(items, 0)
	for _, tt := range []struct {
		name        string
		last        lastTurn
		tools, want int64
	}{
		{"it counts half", lastTurn{items: 2, tokens: guess / 2}, 0, 500},
		{"with the tools", lastTurn{items: 2, tokens: guess}, guess, 500},
		{"it counts more", lastTurn{items: 2, tokens: guess * 2}, 0, 1_000},
		{"it counted nothing", lastTurn{}, 0, 1_000},
	} {
		if got := (older{items: items}).asCounted(1_000, tt.last, tt.tools); got < tt.want-2 || got > tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

// TestShortenedLeaves: the tools a search found stay, however much is said of them; so does
// a picture that the model has no tool to look at again.
func TestShortenedLeaves(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	search, look := modeltest.ToolSearchCall("c1", `{"query":"refund"}`), modeltest.Call("c1", "view_image", `{"path":"a.png"}`)
	found := codexapi.ToolResult(search, codexapi.Result{Tools: []codexapi.Tool{codexapi.FunctionTool("refund", page("1"), []byte(`{}`))}})
	seen := codexapi.ToolResult(look, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart("data:image/png;base64,iVBO")}})
	for _, tt := range []struct {
		name      string
		call, out codexapi.Item
		looks     bool // there is view_image
		want      []int
	}{
		{"tools", search, found, true, []int{4}},
		{"a picture", look, seen, true, []int{2, 4}},
		{"a picture nobody can show", look, seen, false, []int{4}},
	} {
		s, _, _ := archive(t, nil, func(c *Config) {
			if c.Cwd = dir; tt.looks {
				c.Engine.Tools = append(c.Engine.Tools, tools.ViewImage(nil).Spec())
			}
		})
		items := []codexapi.Item{codexapi.UserMessage("一"), tt.call, tt.out}
		for i := range 4 {
			c := modeltest.Call(fmt.Sprint("then_", i), "lookup", "{}")
			items = append(items, c, codexapi.ToolOutput(c, page("2")))
		}
		cfg := s.cfg.Load()
		o, ok := s.older(cfg, s.saving(cfg), items)
		var got []int
		for _, old := range o.look().Old {
			got = append(got, old.At)
		}
		if !ok || !slices.Equal(got, tt.want) {
			t.Errorf("%s: old are %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestShortenedTooHeavy: the server says that a request is too many bytes. Old pictures are
// the most of them, by far: they go, and it is asked again, with no summary.
func TestShortenedTooHeavy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	png := codexapi.ImagePart("data:image/png;base64," + strings.Repeat("iVBO", 100_000))
	s, m, _ := archive(t, func(_ int, p model.Prompt) modeltest.Reply {
		if b, err := json.Marshal(p.Input); err != nil || len(b) > 1<<20 {
			return modeltest.Fail(&codexapi.APIError{StatusCode: 413, Message: "Request Entity Too Large"})
		}
		return modeltest.Answer("好了。")
	}, func(c *Config) { c.Cwd, c.Engine.Tools = dir, append(c.Engine.Tools, tools.ViewImage(nil).Spec()) })
	for i := range 6 {
		c := modeltest.Call(fmt.Sprint("see_", i), "view_image", `{"path":"a.png"}`)
		s.history.Record(c, codexapi.ToolResult(c, codexapi.Result{Parts: []codexapi.ContentPart{png}}))
	}
	s.history.Record(modeltest.Message("final_answer", "看完了。"))
	s.last = lastTurn{by: answerer{model: s.cfg.Load().Engine.ModelName}}
	evs := hears(t, s, "还看吗")
	if told := of[engine.Shortened](evs); ended(evs).Err != nil || len(m.Prompts()) != 2 || len(told) != 1 || told[0].Why != shorten.Heavy || told[0].Pictures != 4 {
		t.Errorf("%d requests, %v; told %+v", len(m.Prompts()), ended(evs).Err, told)
	}
}

// TestShortenedStays goes through all that a tool can have returned: what may go, and what
// has to stay as it is, however old.
func TestShortenedStays(t *testing.T) {
	dir := t.TempDir()
	png := codexapi.ImagePart("data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==")
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	call := func(name, args string) codexapi.Item { return modeltest.Call("c1", name, args) }
	text := func(s string) codexapi.Result { return codexapi.Result{Text: s} }
	parts := func(ps ...codexapi.ContentPart) codexapi.Result { return codexapi.Result{Parts: ps} }
	custom := modeltest.CustomCall("c1", "exec", "text(1)")
	draw := call(tools.ImageGenName, "{}")
	draw.Namespace = tools.ImageGenNamespace
	drawn := fmt.Sprintf("Saved to %q.", filepath.Join(dir, "a.png"))
	for _, tt := range []struct {
		name string
		call codexapi.Item
		r    codexapi.Result
		want string // how what stays begins; "": all of it does
		file string // what the file has; "": none was written
	}{
		{"a page", call("lookup", "{}"), text(page("1")), "[kcodex: an older result, moved", page("1")},
		{"a page in pieces", call("lookup", "{}"), parts(codexapi.TextPart(page("1")), codexapi.TextPart("x")), "[kcodex: an older result, moved", page("1") + "x"},
		{"a command", call("exec_command", "{}"), text("Chunk ID: 1\nWall time: 1.0 seconds\nProcess running with session ID 7\nOriginal token count: 9\nOutput:\n" + page("1")),
			"Chunk ID: 1\nWall time: 1.0 seconds\nProcess running with session ID 7\nOriginal token count: 9\nOutput:\n[kcodex: an older", page("1")},
		{"a script", custom, parts(codexapi.TextPart("Script completed\nWall time 0.1 seconds\nOutput:\n" + page("1"))), "Script completed\nWall time 0.1 seconds\nOutput:\n[kcodex: an older", page("1")},
		{"a short one", call("lookup", "{}"), text("好"), "", ""},
		{"an answer of the user's", call("request_user_input", "{}"), text(page("1")), "", ""},
		{"a question that waits", call("request_user_input_async", "{}"), text(page("1")), "", ""},
		{"a picture in a file", call("view_image", `{"path":"a.png"}`), parts(png), "[kcodex: an older picture, moved out of the conversation to save room. It is in a.png: ", ""},
		{"a picture whose file is gone", call("view_image", `{"path":"b.png"}`), parts(png), "", ""},
		{"a picture in no file", call("lookup", "{}"), parts(codexapi.TextPart(page("1")), png), "", ""},
		{"two pictures", call("view_image", `{"path":"a.png"}`), parts(png, png), "", ""},
		{"a picture that was made", draw, parts(png, codexapi.TextPart(drawn)), drawn + "\n[kcodex: an older picture, moved", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, _ := archive(t, nil, func(c *Config) {
				c.Cwd = dir
				c.Engine.Tools = append(c.Engine.Tools, tools.ViewImage(nil).Spec())
			})
			out := codexapi.ToolResult(tt.call, tt.r)
			s.history.Record(codexapi.UserMessage("一"), tt.call, out)
			for i := range 3 {
				c := modeltest.Call(fmt.Sprint("then_", i), "lookup", "{}")
				s.history.Record(c, codexapi.ToolOutput(c, "x"))
			}
			s.last = lastTurn{by: answerer{model: "another"}} // it costs nothing now
			hears(t, s, "0")
			got := m.Prompts()[0].Input
			i := slices.IndexFunc(got, func(it codexapi.Item) bool { return it.IsToolOutput() && it.CallID == "c1" })
			if tt.want == "" {
				if !promptcache.SameItem(got[i], out) {
					t.Errorf("it was made short: %q", got[i].Result())
				}
				return
			}
			if said := got[i].Output; !strings.HasPrefix(said, tt.want) || got[i].OutputParts != nil || got[i].Type != out.Type {
				t.Errorf("it is %q, want %q first", got[i].Result(), tt.want)
			}
			if tt.file != "" && whole(t, got[i]) != tt.file {
				t.Errorf("the file has %q", whole(t, got[i]))
			}
			files, _ := os.ReadDir(s.outputs.Dir())
			if (len(files) > 0) != (tt.file != "") {
				t.Errorf("%d files were written", len(files))
			}
		})
	}
}

// TestShortenedNotice: what a script says after its call is over has the id of that call.
// It stays, and the call's own result is the one that goes.
func TestShortenedNotice(t *testing.T) {
	s, m, path := archive(t, nil)
	call := modeltest.CustomCall("c1", "exec", "notify(1)")
	notice := codexapi.ScriptNotice(call, 3, page("说"))
	s.materialize()
	s.record(codexapi.UserMessage("一"), call, notice, codexapi.ToolResult(call, codexapi.Result{Text: "Script completed\nWall time 0.1 seconds\nOutput:\n" + page("1")}), notice)
	for i := range 3 {
		c := modeltest.Call(fmt.Sprint("then_", i), "lookup", "{}")
		s.record(c, codexapi.ToolOutput(c, "x"))
	}
	hears(t, s, "0")
	var is []string
	for _, it := range m.Prompts()[0].Input {
		if it.IsToolOutput() && it.CallID == "c1" {
			short := shorten.Done(it.Output)
			is = append(is, map[bool]string{true: "short", false: "whole"}[short])
			if short && whole(t, it) != page("1") {
				t.Errorf("the call's own result is %q now", it.Output)
			}
		}
	}
	if want := []string{"whole", "short", "whole"}; !slices.Equal(is, want) {
		t.Errorf("they are %q, want %q", is, want)
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has another conversation:\n%s\nwant\n%s", saved, now(t, s))
	}
}

// TestShortenedOfAPart: what was too long as it came in is in a file already: no second
// one is written, unless somebody has deleted the first.
func TestShortenedOfAPart(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(fmt.Sprint("deleted: ", gone), func(t *testing.T) {
			long := strings.Repeat(page("长"), 40)
			s, m, _ := archive(t, nil)
			call := modeltest.Call("c1", "lookup", "{}")
			s.record(codexapi.UserMessage("一"), call, codexapi.ToolOutput(call, long))
			for i := range 3 {
				c := modeltest.Call(fmt.Sprint("then_", i), "lookup", "{}")
				s.record(c, codexapi.ToolOutput(c, "x"))
			}
			first := filepath.Join(s.outputs.Dir(), "1.txt")
			if b, err := os.ReadFile(first); err != nil || string(b) != long {
				t.Fatal("it was not saved as it came in", err)
			}
			if gone {
				if err := os.Remove(first); err != nil {
					t.Fatal(err)
				}
			}
			s.last = lastTurn{by: answerer{model: "another"}}
			hears(t, s, "0")
			got := m.Prompts()[0].Input
			i := slices.IndexFunc(got, codexapi.Item.IsToolOutput)
			files, _ := os.ReadDir(s.outputs.Dir())
			if b := whole(t, got[i]); len(files) != 1 || !shorten.Done(got[i].Output) || (b == long) == gone || strings.Contains(got[i].Output, "of which you had a part") == gone || len(spill.Notes(got[i].Output)) != 1 {
				t.Errorf("%d files; it says %q, and the file has %d bytes of %d", len(files), got[i].Output, len(b), len(long))
			}
		})
	}
}

// TestShortenedOfAStart: there was no room for all of it, and the file has the start only.
// The model has the end of it, which is nowhere else: it stays.
func TestShortenedOfAStart(t *testing.T) {
	s, m, _ := archive(t, nil, func(c *Config) { c.OutputLimits = spill.Limits{Output: 20_000} })
	call := modeltest.Call("c1", "lookup", "{}")
	s.record(codexapi.UserMessage("一"), call, codexapi.ToolOutput(call, strings.Repeat(page("长"), 40)))
	for i := range 3 {
		c := modeltest.Call(fmt.Sprint("then_", i), "lookup", "{}")
		s.record(c, codexapi.ToolOutput(c, "x"))
	}
	was := s.history.ForPrompt()[3].Output
	s.last = lastTurn{by: answerer{model: "another"}}
	hears(t, s, "0")
	if got := m.Prompts()[0].Input[3].Output; got != was || !strings.Contains(was, "Only the start of it (") {
		t.Errorf("it is %q, and was %q", got, was)
	}
}

// TestShortenedBeforeWarmup: a warmup sends the conversation ahead as the turn is to send
// it: what is old goes before that, and not after.
func TestShortenedBeforeWarmup(t *testing.T) {
	for after, want := range map[time.Duration]int{time.Hour: 2, 20 * time.Minute: 0} {
		t.Run(after.String(), func(t *testing.T) { synctest.Test(t, func(t *testing.T) { shortenedBeforeWarmup(t, after, want) }) })
	}
}

func shortenedBeforeWarmup(t *testing.T, after time.Duration, want int) {
	m := modeltest.NewFunc(t, looksUp)
	w := &warming{Model: m}
	s, _, path := archive(t, nil, func(c *Config) { c.Engine.Model = w })
	hears(t, s, "4")
	time.Sleep(after)
	submit(t, s, Prewarm{})
	synctest.Wait()
	ps := w.warmed()
	if len(ps) != 1 {
		t.Fatalf("%d warmups", len(ps))
	}
	if short, long := shortIn(ps[0].Input); short != want || long != 4-want {
		t.Errorf("%d are short in the warmup, %d not", short, long)
	}
	if r, saved := fromFile(t, path); saved != now(t, s) || r.last.tokens != s.last.tokens || s.last.tokens == 0 {
		t.Errorf("the file has another conversation, or one of %d tokens and not %d", r.last.tokens, s.last.tokens)
	}
	time.Sleep(20 * time.Minute) // since the warmup: the server has it still
	n := len(m.Prompts())
	evs := hears(t, s, "0")
	if next := m.Prompts()[n].Input; !isPrefix(ps[0].Input, next) || len(of[engine.Shortened](evs)) != 0 {
		t.Error("the turn does not go on from the warmup")
	}
}

// TestRestoreShortened: a line of the file that cannot be gone by is skipped, and the
// conversation is what it was; one for a call that is not there does nothing.
func TestRestoreShortened(t *testing.T) {
	call := modeltest.Call("c1", "lookup", "{}")
	out := codexapi.ToolOutput(call, page("1"))
	other := codexapi.FunctionCallOutput("c9", "x")
	for _, tt := range []struct {
		name    string
		payload any
		want    string
		skipped int
	}{
		{"as it is written", rollout.ShortenedTo([]codexapi.Item{codexapi.ToolOutput(call, "短")}, 5).Payload, "短", 0},
		{"another call's", rollout.ShortenedTo([]codexapi.Item{other}, 0).Payload, page("1"), 0},
		{"none", rollout.ShortenedTo(nil, 5).Payload, page("1"), 1},
		{"a message among them", rollout.ShortenedTo([]codexapi.Item{codexapi.ToolOutput(call, "短"), codexapi.UserMessage("一")}, 5).Payload, page("1"), 1},
		{"more than there were", map[string]any{"outputs": []any{codexapi.Filed(codexapi.ToolOutput(call, "短"))}, "tokens": -5}, page("1"), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(tt.payload)
			if err != nil {
				t.Fatal(err)
			}
			lines := []rollout.Line{{Type: rollout.ShortenedLine, Payload: b}}
			for _, it := range slices.Backward([]codexapi.Item{codexapi.UserMessage("一"), call, out}) {
				b, err := json.Marshal(filed(it).Payload)
				if err != nil {
					t.Fatal(err)
				}
				lines = slices.Insert(lines, 0, rollout.Line{Type: rollout.ResponseItemLine, Payload: b})
			}
			r := Restore(&rollout.Saved{Lines: lines})
			if got := r.items[2].Output; got != tt.want || r.skipped != tt.skipped || len(r.items) != 3 {
				t.Errorf("%.40q, %d skipped", got, r.skipped)
			}
		})
	}
}
