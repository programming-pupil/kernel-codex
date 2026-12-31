package session

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 103: the turn's model cannot open what the server made of the conversation.

// shut is a town whose models are all of different families, and whose server says no to
// what it cannot open, as OpenAI's does: big made it, and nobody else opens it.
func shut(t *testing.T) *place {
	pl := town()
	pl.reply = func(_ int, p model.Prompt) modeltest.Reply {
		for _, it := range p.Input {
			if it.IsSealed() && !strings.HasPrefix(it.EncryptedContent, "for "+p.Model+" ") {
				t.Errorf("%s was sent what is not for it: %.20q", p.Model, it.EncryptedContent)
			}
		}
		return modeltest.Answer(strings.Repeat(long, 3))
	}
	pl.sealed = func(n int, p model.Prompt) modeltest.Reply {
		return modeltest.Items(codexapi.Item{Type: "compaction", ID: "cmp_1", EncryptedContent: "for " + p.Model + " " + strings.Repeat("A", 4_000)})
	}
	return pl
}

// sealedOn is a session there, two turns long, which the server has made short with big.
func sealedOn(t *testing.T, pl *place, change ...func(*Config)) (*Session, string) {
	t.Helper()
	s, path := at(t, pl, append([]func(*Config){reads, byServer}, change...)...)
	turn(t, s, "别动 legacy/")
	turn(t, s, "二")
	sealUp(t, s)
	pl.asked, pl.prompts = nil, nil
	return s, path
}

// again is the session whose file is at path, gone on with.
func again(t *testing.T, pl *place, path string, change ...func(*Config)) *Session {
	t.Helper()
	cfg := config(modeltest.NewFunc(t, pl.answer))
	cfg.Engine.ModelName, cfg.Lookup = "big", pl.lookup
	for _, c := range append([]func(*Config){reads, byServer}, change...) {
		c(&cfg)
	}
	s, _ := resume(t, path, cfg)
	return s
}

// on has a session start on the model called name.
func on(name string) func(*Config) { return func(c *Config) { c.Engine.ModelName = name } }

// whoAndWhy is the Compacting, the HandedOn and the Compacted among evs, zero if there is none.
func whoAndWhy(evs []Event) (c engine.Compacting, h engine.HandedOn, done engine.Compacted) {
	for _, ev := range evs {
		te, _ := ev.Msg.(TurnEvent)
		switch e := te.Event.(type) {
		case engine.Compacting:
			c = e
		case engine.HandedOn:
			h = e
		case engine.Compacted:
			done = e
		}
	}
	return c, h, done
}

// saidIn is the user's words in a request.
func saidIn(p model.Prompt) (out []string) {
	for _, it := range p.Input {
		if it.Role == "user" {
			out = append(out, textOf(it))
		}
	}
	return out
}

// TestGoOnFromWhatWasSaid: the new model reads what was said, and sums that up; it is never
// sent what it cannot open, and the user's new words are not summed up. What comes of it
// everybody can read: the one before too, when the user goes back to it.
func TestGoOnFromWhatWasSaid(t *testing.T) {
	pl := shut(t)
	s, path := sealedOn(t, pl)
	turn(t, s, "三")
	pl.asked, pl.prompts = nil, nil
	switchTo(t, s, "huge")
	evs := hears(t, s, "四")
	if want := []string{"huge summary", "huge turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
		t.Fatalf("asked %q, want %q; %v", pl.asked, want, ended(evs).Err)
	}
	if said := saidIn(pl.prompts[0]); !slices.Equal(said, []string{"别动 legacy/", "二", "三"}) {
		t.Errorf("it sums up what the user said: %q", said)
	}
	if n := len(slices.DeleteFunc(slices.Clone(pl.prompts[0].Input), func(it codexapi.Item) bool { return it.Role != "assistant" })); n != 3 {
		t.Errorf("and %d answers, of 3", n)
	}
	if said := saidIn(pl.prompts[1]); !slices.Equal(said, []string{"别动 legacy/", "二", "三", textOf(pl.prompts[1].Input[compact.Last(pl.prompts[1].Input)]), "四"}) {
		t.Errorf("it goes on from %q", said)
	}
	c, h, done := whoAndWhy(evs)
	if c.Why != engine.Sealed || c.By != "" || c.From != engine.FromSaid || c.Phase != engine.BeforeTurn || c.Size.Total() == 0 || c.Unopened == nil ||
		c.Unopened.Model != "big" || c.Unopened.CompHash != "h-big" || c.Unopened.Provider != "openai" || c.Unopened.Chars < 4_000 || c.Unopened.Said != nil {
		t.Errorf("%+v, %+v", c, c.Unopened)
	}
	if h != (engine.HandedOn{}) || done.Summary == "" || done.Of != engine.FromSaid || done.Sealed != nil || done.Left != 0 {
		t.Errorf("%+v, %+v", h, done)
	}
	if r, saved := fromFile(t, path); saved != now(t, s) || r.sealedBy != nil || sealedIn(r.items) {
		t.Errorf("the file has another conversation, by %+v", r.sealedBy)
	}
	pl.asked = nil
	switchTo(t, s, "big")
	turn(t, s, "五")
	switchTo(t, s, "huge")
	turn(t, s, "六")
	if want := []string{"big turn", "huge turn"}; !slices.Equal(pl.asked, want) {
		t.Errorf("back and forth: asked %q, want %q", pl.asked, want)
	}
	// And the server is not asked any more: the next one would be shut to one of them again.
	pl.asked = nil
	evs, _ = compactNow(t, s, "")
	if !slices.Equal(pl.asked, []string{"huge summary"}) || countOf[engine.NotByServer](evs) != 0 {
		t.Errorf("then: asked %q, %q", pl.asked, happened(evs))
	}
}

// countOf is how many events of the turn are an E.
func countOf[E engine.Event](evs []Event) (n int) {
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if _, ok := te.Event.(E); ok {
				n++
			}
		}
	}
	return n
}

// TestToldOnceOfTheServer: that the server is not asked any more is said once, with the
// reason.
func TestToldOnceOfTheServer(t *testing.T) {
	s, _ := sealedOn(t, shut(t))
	switchTo(t, s, "huge")
	evs := hears(t, s, "三")
	var told []engine.NotByServer
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := te.Event.(engine.NotByServer); ok {
				told = append(told, e)
			}
		}
	}
	if len(told) != 1 || !told[0].Never || !errors.Is(told[0].Err, errNotAll) {
		t.Errorf("%+v", told)
	}
}

// TestGoOnElsewhere: another provider, another API, the same model with another comp_hash,
// a session that is resumed on another model. Each time what was said is there to read, and
// nobody is sent what is not for them.
func TestGoOnElsewhere(t *testing.T) {
	corp := func(c *Config) { c.Provider, c.NoCompaction, c.CompactBy = "corp", true, "" }
	for _, tt := range []struct {
		name   string
		change []func(*Config)
		want   []string
	}{
		{"the same one", nil, []string{"big turn"}},
		{"another model", []func(*Config){on("huge")}, []string{"huge summary", "huge turn"}},
		{"another provider, whose server does not know the item", []func(*Config){corp}, []string{"big summary", "big turn"}},
		{"its comp_hash is another by now", []func(*Config){func(c *Config) {
			was := c.Lookup
			c.Lookup = func(name string) models.Info { m := was(name); m.CompHash = "h-new"; return m }
		}}, []string{"big summary", "big turn"}},
		{"another API", []func(*Config){func(c *Config) { c.CompactBy, c.Engine.Model = "", plainAPI{c.Engine.Model} }}, []string{"big summary", "big turn"}},
	} {
		pl := shut(t)
		s, path := sealedOn(t, pl)
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		s = again(t, pl, path, tt.change...)
		if done := turn(t, s, "三"); done.Err != nil || !slices.Equal(pl.asked, tt.want) {
			t.Errorf("%s: asked %q, want %q; %v", tt.name, pl.asked, tt.want, done.Err)
		}
		if len(tt.want) > 1 && !slices.Equal(saidIn(pl.prompts[0]), []string{"别动 legacy/", "二"}) {
			t.Errorf("%s: it sums up %q", tt.name, saidIn(pl.prompts[0]))
		}
	}
}

// plainAPI is a model whose API has no place for what only a server can read.
type plainAPI struct{ model.Model }

func (plainAPI) Capabilities() model.Capabilities { return model.Capabilities{API: "plain"} }

// TestWhoSumsItUp: the turn's model, if it has room for half of what was said; else the one
// before, of what was said, if that has; else that one, of what the server made. Whoever is
// first, the other is second.
func TestWhoSumsItUp(t *testing.T) {
	for _, tt := range []struct {
		name  string
		small int64            // the window of the new one
		big   int64            // and by now that of the one before
		gone  map[string]error // who cannot be asked
		want  []string
		reads string // what the first summary is written of: "said", "sealed"
	}{
		{"there is room", 200_000, 100_000, nil, []string{"new summary", "new turn"}, "said"},
		{"for half of it", 9_000, 100_000, nil, []string{"new summary", "new turn"}, "said"},
		{"for less than half", 3_400, 100_000, nil, []string{"big summary", "new turn"}, "said"},
		{"nor has the one before", 3_400, 3_400, nil, []string{"big summary", "new turn"}, "sealed"},
		{"for less than half, and the one before is gone", 3_400, 100_000, map[string]error{"big": notThere("big")}, []string{"big summary no", "new summary", "new turn"}, "said"},
	} {
		pl := shut(t)
		s, _ := sealedOn(t, pl)
		pl.windows["new"], pl.windows["big"], pl.gone = tt.small, tt.big, tt.gone
		switchTo(t, s, "new")
		pl.reply = nil
		evs := hears(t, s, "三")
		if ended(evs).Err != nil || !slices.Equal(pl.asked, tt.want) {
			t.Errorf("%s: asked %q, want %q; %v", tt.name, pl.asked, tt.want, ended(evs).Err)
			continue
		}
		if got := sealedIn(pl.prompts[0].Input); got != (tt.reads == "sealed") {
			t.Errorf("%s: %s", tt.name, describeItems(pl.prompts[0].Input))
		}
		if c, _, _ := whoAndWhy(evs); (c.From == engine.FromHistory) != (tt.reads == "sealed") || c.By != strings.TrimSuffix(strings.Fields(tt.want[0])[0], "new") {
			t.Errorf("%s: %+v", tt.name, c)
		}
	}
}

// TestTheOtherOneThen: the new model cannot sum up what was said: the one before does, of what
// it can open. Neither can: the turn says what each was told, and the conversation, in the
// session and in its file, is as it was.
func TestTheOtherOneThen(t *testing.T) {
	broken := func(p model.Prompt) modeltest.Reply {
		return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "invalid_value", Message: p.Model + " does not like it"})
	}
	pl := shut(t)
	pl.summary = func(n int, p model.Prompt) modeltest.Reply {
		if p.Model == "huge" {
			return broken(p)
		}
		return sums(500)
	}
	s, _ := sealedOn(t, pl)
	switchTo(t, s, "huge")
	evs := hears(t, s, "三")
	if want := []string{"huge summary", "big summary", "huge turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
		t.Errorf("asked %q, want %q; %v", pl.asked, want, ended(evs).Err)
	}
	if !sealedIn(pl.prompts[1].Input) || pl.prompts[1].Model != "big" {
		t.Errorf("big sums up %q", describeItems(pl.prompts[1].Input))
	}
	if _, h, done := whoAndWhy(evs); h.From != "huge" || h.To != "big" || h.Of != engine.FromHistory || h.Err == nil || done.Of != engine.FromHistory {
		t.Errorf("%+v, %+v", h, done)
	}

	pl = shut(t)
	pl.summary = func(_ int, p model.Prompt) modeltest.Reply { return broken(p) }
	s, path := sealedOn(t, pl)
	switchTo(t, s, "huge")
	was, _ := fromFile(t, path)
	err := turn(t, s, "三").Err
	if err == nil || !strings.Contains(err.Error(), "huge does not like it") || !strings.Contains(err.Error(), "big does not like it") {
		t.Errorf("neither can: %v", err)
	}
	r, saved := fromFile(t, path)
	if n := len(r.items) - len(was.items); n != 1 || onFile(t, r.items[:len(was.items)]) != onFile(t, was.items) || saved != now(t, s) || r.sealedBy == nil {
		t.Errorf("%d items more, by %+v", n, r.sealedBy)
	}
	pl.asked, pl.summary = nil, nil
	if done := turn(t, s, "四"); done.Err != nil || !slices.Equal(pl.asked, []string{"huge summary", "huge turn"}) {
		t.Errorf("and with it back: asked %q, %v", pl.asked, done.Err)
	}
	if said := saidIn(pl.prompts[len(pl.prompts)-1]); !slices.Contains(said, "三") || said[len(said)-1] != "四" {
		t.Errorf("what was said meanwhile: %q", said)
	}
}

// TestNobodyCanOpenIt: there is no file to read, and the one before cannot be asked, or is
// another provider's. Nothing is sent, the turn says why, and with the model before all is
// well.
func TestNobodyCanOpenIt(t *testing.T) {
	noFile := func(c *Config) { c.Rollout = nil }
	pl := shut(t)
	s, _ := sealedOn(t, pl, noFile)
	switchTo(t, s, "huge")
	evs := hears(t, s, "三")
	if want := []string{"big summary", "huge turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) || !sealedIn(pl.prompts[0].Input) {
		t.Errorf("no file: asked %q, want %q; %v", pl.asked, want, ended(evs).Err)
	}

	pl = shut(t)
	var barred atomic.Bool
	s, _ = sealedOn(t, pl, noFile, func(c *Config) {
		c.Check = func(st Settings) error {
			if st.Model == "big" && barred.Load() {
				return errors.New("big is not allowed")
			}
			return nil
		}
	})
	was := now(t, s)
	switchTo(t, s, "huge")
	barred.Store(true)
	evs = hears(t, s, "三")
	var un *UnopenedError
	if err := ended(evs).Err; !errors.As(err, &un) || !errors.Is(err, errNoFile) || un.Model != "huge" || un.By.Model != "big" || un.Off || len(pl.asked) != 0 {
		t.Errorf("asked %q, %v", pl.asked, err)
	} else if !strings.Contains(err.Error(), "with big, and huge cannot open it, nor is there anybody to make it short again: the session has no file. Go on with big, or start a new session") {
		t.Error(err)
	}
	if got := now(t, s); !strings.HasPrefix(got, strings.TrimSuffix(was, "]")) || ended(evs).Result.Requests != 0 {
		t.Error("the conversation is another")
	}
	barred.Store(false)
	switchTo(t, s, "big")
	if done := turn(t, s, "四"); done.Err != nil || !slices.Equal(pl.asked, []string{"big turn"}) {
		t.Errorf("back on big: asked %q, %v", pl.asked, done.Err)
	}
}

// TestUnopenedAndOff: with auto_compaction off nobody makes a conversation short unasked. The
// turn says what to do; and to do it helps.
func TestUnopenedAndOff(t *testing.T) {
	pl := shut(t)
	s, _ := sealedOn(t, pl, func(c *Config) { c.AutoCompact.Off = true })
	switchTo(t, s, "huge")
	var un *UnopenedError
	if err := turn(t, s, "三").Err; !errors.As(err, &un) || !un.Off || len(pl.asked) != 0 || !strings.Contains(err.Error(), "kcodex exec compact), or go back to big") {
		t.Errorf("asked %q, %v", pl.asked, err)
	}
	evs, done := compactNow(t, s, "")
	if c, _, _ := whoAndWhy(evs); done.Err != nil || c.Phase != engine.Asked || c.From != engine.FromSaid || c.Unopened == nil {
		t.Errorf("%+v, %v", c, done.Err)
	}
	if done := turn(t, s, "四"); done.Err != nil || !slices.Equal(pl.asked, []string{"huge summary", "huge turn"}) {
		t.Errorf("asked %q, %v", pl.asked, done.Err)
	}
	if said := saidIn(pl.prompts[1]); !slices.Contains(said, "三") {
		t.Errorf("what the user said to the turn that did not go on is lost: %q", said)
	}
}

// TestCompactAnother: nothing was said since the server made it short, and the user has
// another model make it short: there is something to do all the same.
func TestCompactAnother(t *testing.T) {
	pl := shut(t)
	s, _ := sealedOn(t, pl)
	if _, done := compactNow(t, s, ""); !errors.Is(done.Err, ErrNothingToCompact) {
		t.Errorf("on the same: %v", done.Err)
	}
	switchTo(t, s, "huge")
	if _, done := compactNow(t, s, "端口号"); done.Err != nil || !slices.Equal(pl.asked, []string{"huge summary"}) || sealedIn(s.history.ForPrompt()) {
		t.Errorf("asked %q, %v", pl.asked, done.Err)
	}
}

// TestNoWarmupWithIt: no warmup goes out with what the server cannot open: it would say no.
func TestNoWarmupWithIt(t *testing.T) {
	pl := shut(t)
	var warm *warming
	s, _ := sealedOn(t, pl, func(c *Config) {
		warm = &warming{Model: c.Engine.Model.(*modeltest.Model)}
		c.Engine.Model = warm
	})
	warmups := func(name string) int {
		switchTo(t, s, name)
		submit(t, s, Prewarm{})
		turn(t, s, "好")
		n := len(warm.warmups)
		warm.warmups = nil
		return n
	}
	if n := warmups("big"); n != 1 {
		t.Errorf("%d warmups for big", n)
	}
	if n := warmups("huge"); n != 0 {
		t.Errorf("%d warmups for huge, which cannot open it", n)
	}
	if n := warmups("huge"); n != 1 {
		t.Errorf("%d warmups for huge, which can read all of it now", n)
	}
}

// TestNoThoughtsInIt: what the one before thought does not go to whoever reads what was said.
func TestNoThoughtsInIt(t *testing.T) {
	pl := shut(t)
	answer := pl.reply
	pl.reply = func(n int, p model.Prompt) modeltest.Reply {
		if n > 1 {
			return answer(n, p)
		}
		text := codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "想"}}}
		return modeltest.Items(modeltest.Thought(""), modeltest.Call("call_1", "lookup", `{}`), text)
	}
	s, _ := sealedOn(t, pl)
	switchTo(t, s, "huge")
	turn(t, s, "三")
	var thoughts []codexapi.Item
	for _, it := range pl.prompts[0].Input {
		if it.Type == "reasoning" {
			thoughts = append(thoughts, it)
		}
	}
	if len(thoughts) != 1 || thoughts[0].EncryptedContent != "" {
		t.Errorf("it is sent %+v", thoughts)
	}
}

// TestStoppedWhileItReads: the user stops the turn while the new one reads what was said: the
// conversation is as it was, with what they said in it.
func TestStoppedWhileItReads(t *testing.T) {
	pl := shut(t)
	gate := modeltest.NewGate()
	pl.summary = func(int, model.Prompt) modeltest.Reply { return sums(100).Hold(0, gate) }
	s, path := sealedOn(t, pl)
	switchTo(t, s, "huge")
	start, err := s.StartTurn(t.Context(), "三")
	if err != nil {
		t.Fatal(err)
	}
	gate.Wait(t)
	submit(t, s, Interrupt{})
	toEnd(t, s, start.TurnID)
	if r, saved := fromFile(t, path); saved != now(t, s) || r.sealedBy == nil || !sealedIn(r.items) || !slices.Contains(saidIn(model.Prompt{Input: r.items}), "三") {
		t.Errorf("%q, by %+v", describeItems(r.items), r.sealedBy)
	}
}
