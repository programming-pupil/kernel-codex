package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 103: nobody knew that it could not be opened, till the server said so.

// OpenAI's words, both of 2026-12-31.
func incompatible() error {
	return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "compaction_model_incompatible", Param: "model",
		Message: "The selected model is incompatible with a compaction in this conversation."}
}

func notVerified(id string) error {
	return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_encrypted_content",
		Message: "The encrypted content for item " + id + " could not be verified. Reason: Encrypted content could not be decrypted or parsed."}
}

// locks is a server that opens what it made with a key, and has another one from time to time:
// the items of other keys it does not open, and says no to the first there is.
type locks struct {
	*place
	key   string
	keys  func() string // the next key, with each request; nil: key
	mute  bool          // it does not say which item
	heard []model.Prompt
}

func newLocks() *locks {
	l := &locks{place: town(), key: "k1"}
	n := 0
	id := func(kind string) string { n++; return kind + "_" + string(rune('a'+n%26)) + strings.Repeat("0", n/26) }
	l.shut = func(p model.Prompt) error {
		if l.keys != nil {
			l.key = l.keys()
		}
		for _, it := range p.Input {
			if s := it.EncryptedContent; s != "" && !strings.HasPrefix(s, l.key+" ") {
				if l.mute {
					return notVerified("(unknown)")
				}
				return notVerified(it.ID)
			}
		}
		l.heard = append(l.heard, p)
		return nil
	}
	l.reply = func(_ int, p model.Prompt) modeltest.Reply {
		i := id("rs")
		thought := codexapi.Item{Type: "reasoning", ID: i, EncryptedContent: l.key + " " + i}
		return modeltest.Items(thought, modeltest.Message("final_answer", strings.Repeat(long, 3)))
	}
	l.sealed = func(int, model.Prompt) modeltest.Reply {
		return modeltest.Items(codexapi.Item{Type: "compaction", ID: id("cmp"), EncryptedContent: l.key + " " + strings.Repeat("A", 4_000)})
	}
	return l
}

// reset forgets what was asked so far.
func (l *locks) reset() { l.asked, l.prompts, l.heard = nil, nil, nil }

// thoughtsIn is how many there are in items that only a server can read.
func thoughtsIn(items []codexapi.Item) (n int) {
	for _, it := range items {
		if isSealedThought(it) {
			n++
		}
	}
	return n
}

// TestTheServerSaysSo: nothing is known of the new model, so it is sent the conversation as it
// is. The server says no, once: then what was said is summed up, and the turn goes on, with
// the user's words after that, and every turn after it.
func TestTheServerSaysSo(t *testing.T) {
	pl := town()
	pl.reply = long2
	pl.shut = func(p model.Prompt) error {
		if p.Model == "plain" && sealedIn(p.Input) {
			return incompatible()
		}
		return nil
	}
	pl.windows["plain"] = 200_000
	s, path := at(t, pl, reads, byServer, func(c *Config) {
		was := c.Lookup
		c.Lookup = func(name string) models.Info {
			m := was(name)
			if name == "plain" {
				m.CompHash = ""
			}
			return m
		}
	})
	turn(t, s, "别动 legacy/")
	turn(t, s, "二")
	sealUp(t, s)
	pl.asked, pl.prompts = nil, nil
	switchTo(t, s, "plain")
	evs := hears(t, s, "三")
	if want := []string{"plain turn shut", "plain summary", "plain turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
		t.Fatalf("asked %q, want %q; %v", pl.asked, want, ended(evs).Err)
	}
	if n := ended(evs).Result.Requests; n != 3 {
		t.Errorf("%d requests by its own count", n)
	}
	if said := saidIn(pl.prompts[1]); !slices.Equal(said, []string{"别动 legacy/", "二"}) {
		t.Errorf("it sums up %q", said)
	}
	last := pl.prompts[2].Input
	if textOf(last[len(last)-1]) != "三" || fragment.Last(last, fragment.ConversationSummary) != len(last)-2 {
		t.Errorf("it goes on from %q", describeItems(last))
	}
	c, _, done := whoAndWhy(evs)
	var ae *codexapi.APIError
	if c.Phase != engine.BeforeTurn || c.Why != engine.Sealed || c.From != engine.FromSaid || c.Unopened == nil || !errors.As(c.Unopened.Said, &ae) || done.Of != engine.FromSaid || countOf[engine.ThoughtsLeftOut](evs) != 0 {
		t.Errorf("%+v, %+v", c, c.Unopened)
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Error("the file has another conversation")
	}
	pl.asked = nil
	turn(t, s, "四")
	if !slices.Equal(pl.asked, []string{"plain turn"}) {
		t.Errorf("the next turn: %q", pl.asked)
	}

	// What the server makes with this model, in the middle of a reply, this model opens: what was
	// said of the other thing is forgotten with it.
	pl.shut, pl.reply = nil, func(int, model.Prompt) modeltest.Reply {
		return modeltest.Items(codexapi.Item{Type: "compaction", ID: "cmp_9", EncryptedContent: "x"}, modeltest.Message("final_answer", "好。"))
	}
	turn(t, s, "五")
	pl.asked, pl.reply = nil, nil
	if done := turn(t, s, "六"); done.Err != nil || !slices.Equal(pl.asked, []string{"plain turn"}) {
		t.Errorf("after its own: asked %q, %v", pl.asked, done.Err)
	}
}

// TestAnotherKey: the same model, the same server, a key of another organization, as the
// session is resumed. What was thought is left out, and what the server had made is made
// again, of what was said. The history has the thoughts as before.
func TestAnotherKey(t *testing.T) {
	for _, tt := range []struct {
		name string
		mute bool
		want []string
	}{
		// The sealed one is before the thought: that is named first, and made again; the summary
		// has no thought to open, and the conversation none either.
		{"it says which", false, []string{"big turn shut", "big summary", "big turn"}},
		{"it does not: a thought costs nothing, and goes first", true, []string{"big turn shut", "big turn shut", "big summary", "big turn"}},
	} {
		l := newLocks()
		s, path := sealedOn(t, l.place)
		turn(t, s, "三")
		if n := thoughtsIn(s.history.ForPrompt()); n != 1 || !sealedIn(s.history.ForPrompt()) {
			t.Fatalf("%d thoughts", n)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		l.key, l.mute = "k2", tt.mute
		l.reset()
		s = again(t, l.place, path)
		if done := turn(t, s, "四"); done.Err != nil || !slices.Equal(l.asked, tt.want) {
			t.Errorf("%s: asked %q, want %q; %v", tt.name, l.asked, tt.want, done.Err)
			continue
		}
		if said := saidIn(l.heard[0]); !slices.Equal(said, []string{"别动 legacy/", "二", "三"}) || thoughtsIn(l.heard[0].Input) != 0 {
			t.Errorf("%s: it sums up %q, with %d thoughts", tt.name, said, thoughtsIn(l.heard[0].Input))
		}
		l.reset()
		if done := turn(t, s, "五"); done.Err != nil || !slices.Equal(l.asked, []string{"big turn"}) || thoughtsIn(l.heard[0].Input) != 1 {
			t.Errorf("%s: then: asked %q, %v", tt.name, l.asked, done.Err)
		}
	}
}

// TestThoughtsLeftOut: only thoughts: they are left out of the request, all that were in it at
// once, and nothing is made short. They stay in the history, and in the file; new ones go out.
func TestThoughtsLeftOut(t *testing.T) {
	l := newLocks()
	s, path := at(t, l.place, reads)
	for _, say := range []string{"一", "二", "三"} {
		turn(t, s, say)
	}
	l.key = "k2"
	l.reset()
	evs := hears(t, s, "四")
	if want := []string{"big turn shut", "big turn"}; ended(evs).Err != nil || !slices.Equal(l.asked, want) || ended(evs).Result.Requests != 2 {
		t.Fatalf("asked %q, want %q; %v", l.asked, want, ended(evs).Err)
	}
	var left []engine.ThoughtsLeftOut
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := te.Event.(engine.ThoughtsLeftOut); ok {
				left = append(left, e)
			}
		}
	}
	if len(left) != 1 || left[0].N != 3 || left[0].All || left[0].Err == nil {
		t.Errorf("%+v", left)
	}
	sent := l.heard[0].Input
	if want := len(l.prompts[0].Input) - 3; len(sent) != want || thoughtsIn(sent) != 0 || !slices.Equal(saidIn(l.heard[0]), []string{"一", "二", "三", "四"}) {
		t.Errorf("it is sent %q", describeItems(sent))
	}
	if r, saved := fromFile(t, path); thoughtsIn(s.history.ForPrompt()) != 4 || thoughtsIn(r.items) != 4 || saved != now(t, s) {
		t.Errorf("%d thoughts in the history, %d in the file", thoughtsIn(s.history.ForPrompt()), thoughtsIn(r.items))
	}
	l.reset()
	if done := turn(t, s, "五"); done.Err != nil || !slices.Equal(l.asked, []string{"big turn"}) || thoughtsIn(l.heard[0].Input) != 1 {
		t.Errorf("then: asked %q, %d thoughts, %v", l.asked, thoughtsIn(l.heard[0].Input), done.Err)
	}
}

// TestWarmupWithoutThoughts: what was refused once does not go out ahead of a turn either.
func TestWarmupWithoutThoughts(t *testing.T) {
	l := newLocks()
	var warm *warming
	s, _ := at(t, l.place, reads, func(c *Config) {
		warm = &warming{Model: c.Engine.Model.(*modeltest.Model)}
		c.Engine.Model = warm
	})
	turn(t, s, "一")
	l.key = "k2"
	turn(t, s, "二") // without the first thought, and with one of its own after it
	warm.warmups = nil
	submit(t, s, Prewarm{})
	turn(t, s, "三")
	if len(warm.warmups) != 1 || thoughtsIn(warm.warmups[0].Input) != 1 {
		t.Errorf("%d warmups; the first has %d thoughts, want 1", len(warm.warmups), thoughtsIn(warm.warmups[0].Input))
	}
}

// TestSummaryWithoutThoughts: nor in the request for a summary: the server does not have to say
// no a second time.
func TestSummaryWithoutThoughts(t *testing.T) {
	l := newLocks()
	s, _ := at(t, l.place, reads)
	turn(t, s, "一")
	l.key = "k2"
	turn(t, s, "二")
	l.reset()
	if _, done := compactNow(t, s, ""); done.Err != nil || !slices.Equal(l.asked, []string{"big summary"}) || thoughtsIn(l.prompts[0].Input) != 1 {
		t.Errorf("asked %q, %v", l.asked, done.Err)
	}
}

// TestPlainThoughtsGo: a thought in words is not one that anybody has to open.
func TestPlainThoughtsGo(t *testing.T) {
	words := codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "想"}}}
	if u := (&unread{none: true}); !u.goes(words) || u.goes(modeltest.Thought("k1")) {
		t.Error("with no thought to go out, the one in words stays, or the other goes")
	}
}

// TestManyServers: behind the address there are several servers, each with a key of its own,
// and each request goes to the next one. The second time in a turn no thought goes out any
// more, and the turn comes to its end; so do those after it, with one request each.
func TestManyServers(t *testing.T) {
	l := newLocks()
	n := 0
	l.keys = func() string { n++; return "k" + string(rune('0'+n%10)) }
	calls := 3
	answer := l.reply
	l.reply = func(i int, p model.Prompt) modeltest.Reply {
		if calls--; calls < 0 {
			return answer(i, p)
		}
		return modeltest.Items(codexapi.Item{Type: "reasoning", ID: "rs_x", EncryptedContent: l.key + " x"}, modeltest.Call("call_"+string(rune('0'+calls)), "lookup", `{}`))
	}
	s, _ := at(t, l.place, reads)
	evs := hears(t, s, "一")
	want := []string{"big turn", "big turn shut", "big turn", "big turn shut", "big turn", "big turn"}
	if ended(evs).Err != nil || !slices.Equal(l.asked, want) || countOf[engine.ThoughtsLeftOut](evs) != 2 {
		t.Errorf("asked %q, want %q; %v", l.asked, want, ended(evs).Err)
	}
	l.reset()
	turn(t, s, "二")
	turn(t, s, "三")
	if !slices.Equal(l.asked, []string{"big turn", "big turn"}) {
		t.Errorf("then: %q", l.asked)
	}
}

// TestItSaysSoAnyway: the server says no whatever it is sent. The turn ends, with what it said.
func TestItSaysSoAnyway(t *testing.T) {
	l := newLocks()
	s, _ := sealedOn(t, l.place)
	turn(t, s, "三")
	l.reset()
	l.shut = func(p model.Prompt) error { return notVerified("rs_nowhere") }
	done := turn(t, s, "四")
	// Without the thoughts; then from what was said, which the other cannot do either, for
	// there is no other.
	if want := []string{"big turn shut", "big turn shut", "big summary shut"}; !slices.Equal(l.asked, want) || done.Err == nil || !strings.Contains(done.Err.Error(), "could not be verified") {
		t.Errorf("asked %q, want %q; %v", l.asked, want, done.Err)
	}
	// It is not sent again what it said no to.
	l.reset()
	if turn(t, s, "五"); !slices.Equal(l.asked, []string{"big summary shut"}) {
		t.Errorf("the next turn asked %q", l.asked)
	}
	l.shut = nil
	l.reset()
	if done := turn(t, s, "六"); done.Err != nil || !slices.Equal(l.asked, []string{"big summary", "big turn"}) {
		t.Errorf("and when it is well again: %q, %v", l.asked, done.Err)
	}
}

// TestItSaysSoOfTheSummary: the first request after the session is resumed is the one for the
// summary: the user asks for it, or the conversation is over the line. It is asked again, of
// what was said.
func TestItSaysSoOfTheSummary(t *testing.T) {
	setUp := func(change ...func(*Config)) (*Session, *locks) {
		l := newLocks()
		s, path := sealedOn(t, l.place)
		l.counts = 3_000 // by the server's count
		turn(t, s, "三")
		l.counts = 0
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		l.key = "k2"
		l.reset()
		return again(t, l.place, path, change...), l
	}
	s, l := setUp()
	evs, done := compactNow(t, s, "端口号")
	if want := []string{"big summary shut", "big summary"}; done.Err != nil || !slices.Equal(l.asked, want) || done.Result.Requests != 2 {
		t.Errorf("asked %q, want %q; %v", l.asked, want, done.Err)
	}
	if c, _, d := whoAndWhy(evs); c.Phase != engine.Asked || c.Unopened == nil || c.Unopened.Said == nil || d.Of != engine.FromSaid {
		t.Errorf("%+v, %+v", c, d)
	}
	s, l = setUp()
	if _, done = compactNow(t, s, ""); done.Err != nil || !slices.Equal(l.asked, []string{"big sealed shut", "big summary"}) {
		t.Errorf("the server was to do it: asked %q, %v", l.asked, done.Err)
	}
	s, l = setUp(func(c *Config) {
		was := c.Lookup
		c.Lookup = func(name string) models.Info { m := was(name); m.AutoCompactTokenLimit = 2_000; return m }
	})
	evs = hears(t, s, "四")
	if want := []string{"big sealed shut", "big summary", "big turn"}; ended(evs).Err != nil || !slices.Equal(l.asked, want) {
		t.Errorf("over the line: asked %q, want %q; %v", l.asked, want, ended(evs).Err)
	}
	if n := countOf[engine.Compacted](evs); n != 1 {
		t.Errorf("made short %d times", n)
	}
	if said := saidIn(l.heard[0]); !slices.Equal(said, []string{"别动 legacy/", "二", "三"}) {
		t.Errorf("it sums up %q", said)
	}
}

// TestItSaysSoAndOff: with auto_compaction off the turn ends, with what the server said and
// what to do; the next one does not send it again.
func TestItSaysSoAndOff(t *testing.T) {
	l := newLocks()
	s, _ := sealedOn(t, l.place, func(c *Config) { c.AutoCompact.Off = true })
	l.key = "k2"
	var un *UnopenedError
	if err := turn(t, s, "三").Err; !errors.As(err, &un) || un.Said == nil || !un.Off || !slices.Equal(l.asked, []string{"big turn shut"}) || !strings.Contains(err.Error(), "could not be verified") {
		t.Errorf("asked %q, %v", l.asked, err)
	}
	l.reset()
	if err := turn(t, s, "四").Err; !errors.As(err, &un) || len(l.asked) != 0 {
		t.Errorf("then: asked %q, %v", l.asked, err)
	}
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Error(done.Err)
	}
	if done := turn(t, s, "五"); done.Err != nil || !slices.Equal(l.asked, []string{"big summary", "big turn"}) {
		t.Errorf("made short: asked %q, %v", l.asked, done.Err)
	}
}

// TestItSaysSoInATurn: the model has called a tool, and the server says no to the request with
// the output. All of it is summed up, the turn's own part too, and the turn goes on.
func TestItSaysSoInATurn(t *testing.T) {
	l := newLocks()
	s, _ := sealedOn(t, l.place)
	answer, called := l.reply, false
	l.reply = func(n int, p model.Prompt) modeltest.Reply {
		if called {
			return answer(n, p)
		}
		called, l.key = true, "k2"
		return modeltest.Items(modeltest.Call("call_9", "lookup", `{"q":"b"}`))
	}
	evs := hears(t, s, "三")
	if want := []string{"big turn", "big turn shut", "big summary", "big turn"}; ended(evs).Err != nil || !slices.Equal(l.asked, want) {
		t.Fatalf("asked %q, want %q; %v", l.asked, want, ended(evs).Err)
	}
	if c, _, _ := whoAndWhy(evs); c.Phase != engine.WithinTurn {
		t.Errorf("%+v", c)
	}
	sums := l.prompts[2].Input
	if i := slices.IndexFunc(sums, func(it codexapi.Item) bool { return it.CallID == "call_9" && it.IsToolOutput() }); i < 0 || !slices.Equal(saidIn(l.prompts[2]), []string{"别动 legacy/", "二", "三"}) {
		t.Errorf("it sums up %q", describeItems(sums))
	}
}

// TestSteeredMeanwhile: the user says more while the request that is refused is on its way.
func TestSteeredMeanwhile(t *testing.T) {
	l := newLocks()
	s, _ := sealedOn(t, l.place)
	l.key = "k2"
	shut := l.shut
	l.shut = func(p model.Prompt) error {
		err := shut(p)
		if err != nil && len(l.asked) == 0 {
			r, _ := s.Steer(context.Background(), "还有", "")
			if r, serr := s.Steer(context.Background(), "还有", r.Running); serr != nil || !r.Steered {
				t.Errorf("%+v, %v", r, serr)
			}
		}
		return err
	}
	evs := hears(t, s, "三")
	if want := []string{"big turn shut", "big summary", "big turn"}; ended(evs).Err != nil || !slices.Equal(l.asked, want) {
		t.Fatalf("asked %q, want %q; %v", l.asked, want, ended(evs).Err)
	}
	if said := saidIn(l.prompts[1]); !slices.Equal(said, []string{"别动 legacy/", "二"}) {
		t.Errorf("it sums up %q", said)
	}
	if said := saidIn(l.prompts[2]); !slices.Equal(said[len(said)-2:], []string{"三", "还有"}) {
		t.Errorf("it goes on with %q", said)
	}
}

// TestNobodyIsLeft: no file, and the one that made it cannot open it any more: both said so.
func TestNobodyIsLeft(t *testing.T) {
	l := newLocks()
	s, _ := sealedOn(t, l.place, func(c *Config) { c.Rollout = nil })
	switchTo(t, s, "huge")
	l.key = "k2"
	var un *UnopenedError
	err := turn(t, s, "三").Err
	if !errors.As(err, &un) || un.Asked != "big" || un.Err == nil || !errors.Is(err, errNoFile) || !slices.Equal(l.asked, []string{"big summary shut"}) ||
		!strings.Contains(err.Error(), "and big could not sum it up (") || !strings.HasSuffix(err.Error(), ". Start a new session") {
		t.Errorf("asked %q, %v", l.asked, err)
	}
	l.reset()
	if err := turn(t, s, "四").Err; !errors.As(err, &un) || un.Asked != "" || !un.Gone || len(l.asked) != 0 {
		t.Errorf("then: asked %q, %v", l.asked, err)
	}
}

// TestNoPlaceForThoughts: an API that has no place for them is not sent any (Lesson 31: it
// would refuse to, before anything goes out).
func TestNoPlaceForThoughts(t *testing.T) {
	l := newLocks()
	s, path := at(t, l.place, reads)
	turn(t, s, "一")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.reset()
	s = again(t, l.place, path, func(c *Config) { c.CompactBy, c.Engine.Model = "", plainAPI{c.Engine.Model} })
	if evs := hears(t, s, "二"); ended(evs).Err != nil || len(l.prompts) != 1 || thoughtsIn(l.prompts[0].Input) != 0 || countOf[engine.ThoughtsLeftOut](evs) != 0 {
		t.Errorf("%d requests, %v", len(l.prompts), ended(evs).Err)
	}
}
