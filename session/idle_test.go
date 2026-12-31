package session

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/quota"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 105: the summary written while nobody is there.

// cached is r, of a conversation of total tokens, all of whose input the server has in its cache
// from then on.
func cached(r modeltest.Reply, total int) modeltest.Reply {
	return withUsage(r, total).Completing(func(c *codexapi.Completed) {
		c.Usage.InputTokensDetails.CachedTokens = total / 2
		c.Usage.InputTokensDetails.CacheWriteTokens = c.Usage.InputTokens - total/2
	})
}

// fresh is r, of a conversation of total tokens the server had nothing of.
func fresh(r modeltest.Reply, total int) modeltest.Reply {
	return withUsage(r, total).Completing(func(c *codexapi.Completed) { c.Usage.InputTokensDetails.CacheWriteTokens = c.Usage.InputTokens })
}

func calls(n, total int) modeltest.Reply { return cached(step(n, total), total) }

func answered(text string, total int) modeltest.Reply { return cached(modeltest.Answer(text), total) }

// lid is a computer that is put to sleep: its timers stand still, and the clock on the wall goes
// on. What it says of how long ago something was is what clock.Between makes of the two.
type lid struct {
	mu    sync.Mutex
	slept []slept
}

type slept struct {
	at time.Time // by the clock that stands still
	d  time.Duration
}

func (l *lid) sleep(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.slept = append(l.slept, slept{time.Now(), d})
}

func (l *lid) ago(at time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	d := time.Since(at)
	for _, s := range l.slept {
		if s.at.After(at) {
			d += s.d
		}
	}
	return d
}

// atRest is a session of a conversation of 200,000 tokens, about none of which are old outputs,
// that is over with its turn.
func atRest(t *testing.T, d *desk, change func(*Config)) *Session {
	t.Helper()
	d.turns = append([]modeltest.Reply{fresh(step(1, 150_000), 150_000), answered("看完了。", 200_000)}, d.turns...)
	s := atDesk(t, d, nil, func(c *Config) {
		window(300_000, 0)(c)
		c.AutoCompact.Idle = compact.BeforeGone
		if change != nil {
			change(c)
		}
	})
	hears(t, s, "把 a 看一遍")
	return s
}

// away is what the session says of itself while nobody is there for d.
func away(t *testing.T, s *Session, d time.Duration) (evs []Event) {
	t.Helper()
	time.Sleep(d)
	synctest.Wait()
	over, cancel := context.WithCancel(t.Context())
	cancel() // read what is there, wait for nothing
	for {
		ev, err := unspent(over, s)
		if err != nil {
			return evs
		}
		evs = append(evs, ev)
	}
}

// idles is aheads, with what a session does while nobody is there.
func idles(evs []Event) (out []string) {
	for _, ev := range evs {
		te, _ := ev.Msg.(TurnEvent)
		switch e := te.Event.(type) {
		case engine.IdleLook:
			if e.Not != "" {
				out = append(out, "not: "+string(e.Not))
			}
		case engine.AheadReady:
			out = append(out, "there")
		default:
			out = append(out, aheads([]Event{ev})...)
		}
	}
	return out
}

// TestQuiet: who is at work in a session that has something to write a summary of.
func TestQuiet(t *testing.T) {
	going := &warmup{done: make(chan struct{})}
	past := &warmup{done: make(chan struct{})}
	close(past.done)
	for name, tt := range map[string]struct {
		change func(*Session)
		quiet  bool
		in     time.Duration
		ok     bool
	}{
		"nobody":                {func(*Session) {}, true, glance, true},
		"a turn":                {func(s *Session) { s.active = &activeTurn{} }, false, 0, false},
		"a command they typed":  {func(s *Session) { s.besides = []*beside{{}} }, false, 0, false},
		"a warmup":              {func(s *Session) { s.warm = going }, false, glance, true},
		"a warmup that is over": {func(s *Session) { s.warm = past }, true, glance, true},
		"what it has seen":      {func(s *Session) { s.rest.seen = s.extent() }, true, 0, false},
		"nothing":               {func(s *Session) { s.lastRead = lastRead{} }, true, 0, false},
	} {
		s := &Session{lastRead: lastRead{items: 3}, kept: promptcache.Kept{Read: time.Now()}}
		s.cfg.Store(&Config{AutoCompact: compact.When{Idle: compact.BeforeGone}})
		tt.change(s)
		if in, ok := s.idleIn(); s.quiet() != tt.quiet || in != tt.in || ok != tt.ok {
			t.Errorf("%s: quiet %v, look in %v, %v", name, s.quiet(), in, ok)
		}
	}
}

// TestIdleWritten: 25 minutes after the last request a summary is written, of what the server has
// read, and once. The request for it is the last one, the answer to that, and what asks for it. The conversation is as
// it was, and what it cost is in the file.
func TestIdleWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}}
		s := atRest(t, d, nil)
		was := now(t, s)
		if evs := away(t, s, 25*time.Minute-time.Second); len(evs) != 0 {
			t.Fatalf("before: %q", idles(evs))
		}
		evs := away(t, s, 2*time.Second)
		same(t, "after 25 minutes", idles(evs), []string{"begun", "there"})
		look := which(t, of[engine.IdleLook](evs), 0)
		if look.Since != 25*time.Minute || look.Left != 5*time.Minute || look.Size.Total() != 199_990 || look.Bet.Kept != 199_990 || !look.Bet.Worth() || look.Bet.With < compact.Words || look.Bet.With > compact.Words+1_000 {
			t.Errorf("it saw %+v", look)
		}
		if ready := which(t, of[engine.AheadReady](evs), 0); ready.Left != 30*time.Minute || ready.Usage == nil || ready.Usage.TotalTokens != 200_300 {
			t.Errorf("%+v", ready)
		}
		last, asked := which(t, d.asked, 1).Input, which(t, d.side, 0).Input
		if !isPrefix(last, asked) || len(asked) != len(last)+2 || !asked[len(last)].IsFinalAnswer() {
			t.Errorf("the summary is asked for with %q, after %q", order(asked), order(last))
		} else if n := tokencount.Item(asked[len(last)]); look.Bet.New != n+asking {
			t.Errorf("%d tokens are new to the server, and the answer has %d", look.Bet.New, n)
		}
		same(t, "in a day", idles(away(t, s, 24*time.Hour)), nil)
		if got := now(t, s); got != was {
			t.Errorf("the conversation is\n%s", got)
		}
		if got := paidFor(t, s.id, s.rec.Path()); !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "compact_idle") }) {
			t.Errorf("paid for %q", got)
		}
	})
}

// TestIdle: whoever is back within half an hour of the summary goes on from the conversation as it
// is; whoever is not, from the summary, with what came after it word for word.
func TestIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{answered("是。", 200_100), answered("第三个。", 6_000)}}
		s := atRest(t, d, nil)
		same(t, "after 50 minutes", idles(away(t, s, 50*time.Minute)), []string{"begun", "there"}) // 25 after the last request, and 25 after that for the summary
		same(t, "back in time", idles(hears(t, s, "a 是配置吗？")), []string{"request 1"})
		if went := which(t, d.asked, 2).Input; !isPrefix(d.asked[1].Input, went) {
			t.Errorf("they go on from %q", order(went))
		}

		same(t, "a night", idles(away(t, s, 10*time.Hour)), []string{"not: there is one"})
		evs := hears(t, s, "接着看第三个")
		same(t, "back too late", idles(evs), []string{"put in, 3 after it", "request 1"})
		if a := which(t, of[engine.Compacted](evs), 0).Ahead; a == nil || !a.Idle || !a.Cold || a.Away != 10*time.Hour {
			t.Errorf("%+v", a)
		}
		same(t, "they go on from", order(which(t, d.asked, 3).Input), []string{"instructions", "user 把 a 看一遍", "conversation_summary",
			"assistant 看完了。", "user a 是配置吗？", "assistant 是。", "user 接着看第三个"})
		if _, saved := fromFile(t, s.rec.Path()); saved != now(t, s) {
			t.Errorf("the file has\n%s", saved)
		}
	})
}

// TestIdleNot: what a session sees that has no summary written, and that it looks once.
func TestIdleNot(t *testing.T) {
	low := func(used float64) func(*Config) {
		k := quota.NewKeeper()
		says(k, used)
		return func(c *Config) { c.Limits = k }
	}
	for name, tt := range map[string]struct {
		change func(*Config)
		then   func(*testing.T, *Session)
		want   []string
	}{
		"nobody wants it":       {func(c *Config) { c.AutoCompact.Idle = 0 }, nil, nil},
		"nothing is made short": {func(c *Config) { c.AutoCompact.Off = true }, nil, nil},
		"there is no next turn": {func(c *Config) { c.OneTurn = true }, nil, nil},
		"another model is next": {nil, func(t *testing.T, s *Session) { switchTo(t, s, "gpt-6.2-sol") }, []string{"not: the next request is another"}},
		"it is not much":        {func(c *Config) { c.AutoCompact.IdleFrom = 200_000 }, nil, []string{"not: too little to save"}},
		"just enough":           {func(c *Config) { c.AutoCompact.IdleFrom = 199_990 }, nil, []string{"begun", "there"}},
		"the quota is low":      {low(75), nil, []string{"not: the quota is low"}},
		"not yet":               {low(74), nil, []string{"begun", "there"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{}
				if slices.Contains(tt.want, "there") {
					d.sums = []modeltest.Reply{cached(sums(0), 200_300)}
				}
				s := atRest(t, d, tt.change)
				if tt.then != nil {
					tt.then(t, s)
				}
				same(t, "in a day", idles(away(t, s, 24*time.Hour)), tt.want)
			})
		})
	}
}

// TestIdleKept: of a server that never says that it puts anything in its cache, only that it found
// something there, nobody knows for how long that is. Once it has said so, it need not each time.
func TestIdleKept(t *testing.T) {
	found := func(r modeltest.Reply, total int) modeltest.Reply {
		return withUsage(r, total).Completing(func(c *codexapi.Completed) { c.Usage.InputTokensDetails.CachedTokens = c.Usage.InputTokens })
	}
	for name, tt := range map[string]struct {
		first modeltest.Reply
		sums  []modeltest.Reply
		want  []string
	}{
		"never":      {found(step(1, 150_000), 150_000), nil, []string{"not: " + string(engine.NotKept)}},
		"not always": {fresh(step(1, 150_000), 150_000), []modeltest.Reply{cached(sums(0), 200_300)}, []string{"begun", "there"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{turns: []modeltest.Reply{tt.first, found(modeltest.Answer("看完了。"), 200_000)}, sums: tt.sums}
				s := atDesk(t, d, nil, func(c *Config) {
					window(300_000, 0)(c)
					c.AutoCompact.Idle = compact.BeforeGone
				})
				hears(t, s, "把 a 看一遍")
				same(t, "in a day", idles(away(t, s, 24*time.Hour)), tt.want)
			})
		})
	}
}

// TestIdleLid: the lid is closed 20 minutes after the last request. Opened again, the timer has
// still five minutes to go: but the clock on the wall says what is so. Two minutes later there is
// time for a summary yet; an hour later there is none, and nothing is asked.
func TestIdleLid(t *testing.T) {
	for shut, want := range map[time.Duration][]string{
		2 * time.Minute:  {"begun", "there"},
		8 * time.Minute:  {"begun", "there"},
		11 * time.Minute: {"not: too late"},
		time.Hour:        {"not: too late"},
	} {
		t.Run(shut.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{}
				if len(want) == 2 {
					d.sums = []modeltest.Reply{cached(sums(0), 200_300)}
				}
				var l lid
				s := atRest(t, d, func(c *Config) { c.ago = l.ago })
				away(t, s, 20*time.Minute)
				l.sleep(shut)
				evs := away(t, s, max(5*time.Minute-shut, 0)+glance)
				same(t, "awake again", idles(evs), want)
				if look := of[engine.IdleLook](evs); len(look) != 1 || look[0].Since < 20*time.Minute+shut || look[0].Since > 25*time.Minute+max(shut-5*time.Minute, 0)+glance {
					t.Errorf("it saw %+v", look)
				}
				same(t, "later", idles(away(t, s, 3*time.Hour)), nil)
			})
		})
	}
}

// TestIdleInTime: the request for it fails, and is to be sent again: but not once the server may
// have dropped the conversation. Nothing comes of it then, and it is not tried again; the
// conversation is as it was.
func TestIdleInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []time.Time
		d := &desk{}
		s := atRest(t, d, func(c *Config) {
			c.Engine.Retry.Offline = engine.WaitForNetwork
			c.Engine.Model = down{c.Engine.Model, func() { sent = append(sent, time.Now()) }}
		})
		began := time.Now()
		evs := away(t, s, 3*time.Hour)
		same(t, "events", idles(evs), []string{"begun", "dropped: " + errTooLate.Error()})
		if len(sent) < 3 || sent[len(sent)-1].Sub(began) >= 30*time.Minute {
			t.Errorf("it was sent at %v, and the last word was at %v", sent, began)
		}
		if n := len(s.history.ForPrompt()); n != 5 {
			t.Errorf("%d items", n)
		}
	})
}

// down is a model that cannot be reached on the side.
type down struct {
	model.Model
	asked func()
}

func (d down) Aside() (model.Model, func()) { return unreachable(d), func() {} }

type unreachable down

func (d unreachable) Stream(context.Context, model.Prompt) (model.Stream, error) {
	d.asked()
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
}

// TestIdleBackEarly: somebody is back while it is being written. The turn does not wait for it, and
// goes on from the conversation as it is. Once it is there it is kept, for the next time.
func TestIdleBackEarly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300).Hold(0, g)}, turns: []modeltest.Reply{answered("是。", 200_100), answered("第三个。", 6_000)}}
		s := atRest(t, d, nil)
		same(t, "after 26 minutes", idles(away(t, s, 26*time.Minute)), []string{"begun"})
		same(t, "back", idles(hears(t, s, "a 是配置吗？")), []string{"request 1"})
		time.AfterFunc(time.Minute, g.Open)
		evs := away(t, s, 2*time.Minute)
		same(t, "then", idles(evs), []string{"there"})
		if ready := which(t, of[engine.AheadReady](evs), 0); ready.Took != 2*time.Minute || ready.Left != 28*time.Minute+0 {
			t.Errorf("%+v", ready)
		}
		away(t, s, 10*time.Hour)
		same(t, "back too late", idles(hears(t, s, "接着看第三个")), []string{"put in, 3 after it", "request 1"})
	})
}

// TestIdleReadyInTurn: somebody is back, and it is there while a command of their turn runs. The turn
// has sent a request since then, and what the server has is told by that.
func TestIdleReadyInTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300).Hold(0, g)}, turns: []modeltest.Reply{calls(2, 200_200), answered("全过了。", 200_300)}}
		s := atRest(t, d, func(c *Config) {
			run := c.Engine.RunTool
			c.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
				if call.CallID == "call_2" {
					time.Sleep(10 * time.Minute)
				}
				return run(ctx, call)
			}
		})
		same(t, "after 26 minutes", idles(away(t, s, 26*time.Minute)), []string{"begun"})
		time.AfterFunc(5*time.Minute, g.Open)
		if _, err := s.StartTurn(t.Context(), "把测试全跑一遍"); err != nil {
			t.Fatal(err)
		}
		evs := away(t, s, 6*time.Minute)
		same(t, "while it runs", idles(evs), []string{"request 1", "there"})
		if ready := which(t, of[engine.AheadReady](evs), 0); ready.Took != 6*time.Minute || ready.Left != 24*time.Minute {
			t.Errorf("%+v", ready)
		}
		evs = away(t, s, 5*time.Minute)
		same(t, "then", idles(evs), []string{"request 2"})
		if got, want := time.Since(s.kept.Read), time.Minute; got != want {
			t.Errorf("the server read it %v ago, want %v", got, want)
		}
	})
}

// TestIdleAndLine: near the line, there is one already: it is put in at once, and none is begun. If
// so much came since that the conversation would not be much shorter with it, it goes, and
// another is begun: that the user was away once does not cost them the one they need now.
func TestIdleAndLine(t *testing.T) {
	for name, tt := range map[string]struct {
		said string
		sums int
		want []string
	}{
		"at once":       {"有三处要改。", 0, []string{"request 1", "put in, 5 after it", "request 2"}},
		"it is too old": {strings.Repeat("改了 main.go 的一行。", 30_000), 1, []string{"request 1", "dropped: " + errSavesLittle.Error(), "request 2", "begun"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}}
				for range tt.sums {
					d.sums = append(d.sums, cached(sums(0), 260_300))
				}
				d.turns = []modeltest.Reply{
					cached(withUsage(modeltest.Items(modeltest.Message("commentary", tt.said), modeltest.Call("call_2", "lookup", `{"q":"b"}`)), 0), 250_000),
					answered("改好了。", 251_000),
				}
				s := atRest(t, d, nil)
				same(t, "after half an hour", idles(away(t, s, 26*time.Minute)), []string{"begun", "there"})
				same(t, "the next turn", idles(hears(t, s, "把 b 也改了")), tt.want)
				time.Sleep(time.Second) // it has been asked for
				synctest.Wait()
			})
		})
	}
}

// TestAheadAnswer: near the line, the summary for the next turn is asked for with the answer the
// turn ended with: a model whose last word is the user's answers that, and sums up nothing. So
// nothing is asked while a turn has not yet done anything. The answer stays as it is.
func TestAheadAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 250_800)}, turns: []modeltest.Reply{
			calls(1, 100_000), answered("有三处要改。", 200_000), calls(2, 249_000), answered("第二处最急。", 250_000),
		}}
		s := atDesk(t, d, nil, window(300_000, 0))
		hears(t, s, "把 a 看一遍")
		same(t, "the turn", aheads(hears(t, s, "哪一处最急？")), []string{"request 1", "request 2", "begun"})
		time.Sleep(time.Second) // it has been asked for
		synctest.Wait()
		last, side := which(t, d.asked, 3).Input, which(t, d.side, 0).Input
		if !isPrefix(last, side) {
			t.Fatalf("the summary is asked for with %q, after %q", order(side), order(last))
		}
		same(t, "after the last request", order(side[len(last):]), []string{"assistant 第二处最急。", "compaction_prompt"})
	})
}

// TestIdleTold: whoever comes back too late goes on from what they were told, word for word: the
// answers of the turns before are below the summary, and the last one stays where it was. Not so with
// a summary that was begun because the line was near.
func TestIdleTold(t *testing.T) {
	for name, tt := range map[string]struct {
		total int
		away  time.Duration
		told  string
	}{
		"nobody was there":  {200_000, 2 * time.Hour, "\n\n## What the user was told, word for word\n### 把 a 看一遍\na 有三处要改。" + strings.Repeat("第一处在 main.go。", 100)},
		"the line was near": {250_000, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), tt.total+800)}, turns: []modeltest.Reply{
					fresh(step(1, 150_000), 150_000), answered("a 有三处要改。"+strings.Repeat("第一处在 main.go。", 100), 160_000), answered("第二处最急。", tt.total), answered("改好了。", 30_000),
				}}
				s := atDesk(t, d, nil, func(c *Config) {
					window(300_000, 0)(c)
					c.AutoCompact.Idle = compact.BeforeGone
				})
				hears(t, s, "把 a 看一遍")
				hears(t, s, "哪一处最急？")
				for _, look := range of[engine.IdleLook](away(t, s, tt.away+time.Second)) {
					if look.Bet.With < compact.Words+tokencount.Text(tt.told) {
						t.Errorf("with a summary, it has %d tokens, and %d of them are what they were told", look.Bet.With, tokencount.Text(tt.told))
					}
				}
				if side := which(t, d.side, 0).Input; !side[len(side)-2].IsFinalAnswer() || compact.Open(side[:len(side)-1]) {
					t.Errorf("the summary is asked for with %q", order(side))
				}
				hears(t, s, "把那一处改了")
				input := which(t, d.asked, 3).Input
				i := compact.Last(input)
				if i < 0 {
					t.Fatalf("no summary is in %q", order(input))
				}
				if got := inShortAll(input[i : i+1]); !strings.Contains(got, tt.told+"\n</conversation_summary>") || tt.told == "" && strings.Contains(got, "was told") {
					t.Errorf("it says %q", got)
				}
				same(t, "after it", order(input[i+1:]), []string{"assistant 第二处最急。", "user 把那一处改了"})
			})
		})
	}
}

// TestIdleStopped: they said something, and left with nothing done about it: they stopped the turn
// at once, or the reply was empty. What they said is not in the request for the summary: it would be
// answered, and nothing summed up. It stays below the summary, as it is; and what they were told
// before is there, once.
func TestIdleStopped(t *testing.T) {
	for name, tt := range map[string]struct {
		reply func() modeltest.Reply
		after []string
	}{
		"they stopped it": {func() modeltest.Reply { return answered("改好了。", 210_000).Hold(0, modeltest.NewGate()) }, []string{"assistant 看完了。", "user 把 b 改了", "turn_aborted", "user 接着改"}},
		"it said nothing": {func() modeltest.Reply { return cached(modeltest.Items(), 200_100) }, []string{"user 把 b 改了", "user 接着改"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{tt.reply(), answered("改好了。", 30_000)}}
				s := atRest(t, d, nil)
				start, err := s.StartTurn(context.Background(), "把 b 改了")
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				submit(t, s, Interrupt{})
				toEnd(t, s, start.TurnID)
				same(t, "after half an hour", idles(away(t, s, 26*time.Minute)), []string{"begun", "there"})
				side := which(t, d.side, 0).Input
				if at := side[:len(side)-1]; compact.Open(at) {
					t.Errorf("the summary is asked for with %q", order(side))
				}
				time.Sleep(time.Hour)
				hears(t, s, "接着改")
				input := which(t, d.asked, 3).Input
				i := compact.Last(input)
				if i < 0 {
					t.Fatalf("there is no summary: %q", order(input))
				}
				same(t, "after the summary", order(input[i+1:]), tt.after)
				if n := strings.Count(inShortAll(input[i:]), "看完了。"); n != 1 {
					t.Errorf("what they were told before is there %d times: %q", n, inShortAll(input[i:]))
				}
			})
		})
	}
}

// TestIdleThere: there is a summary, for nobody was there, and they are back in time. Then a turn
// ends near the line. That is what the one there is good for, too: no other is written.
func TestIdleThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{answered("有三处要改。", 250_000)}}
		s := atRest(t, d, nil)
		same(t, "after half an hour", idles(away(t, s, 26*time.Minute)), []string{"begun", "there"})
		same(t, "near the line", idles(hears(t, s, "有几处要改？")), []string{"request 1"})
		same(t, "after that", idles(away(t, s, time.Second)), nil)
	})
}

// TestIdleAfterFailed: the one that was begun near the line, once the turn was over, came to
// nothing. That is no reason to have none written while nobody is there; and one that failed then
// is none not to have one written near the line.
func TestIdleAfterFailed(t *testing.T) {
	down := modeltest.Fail(&codexapi.APIError{StatusCode: 400, Message: "no"})
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{down, down, cached(sums(0), 250_300).Hold(0, modeltest.NewGate())}, turns: []modeltest.Reply{calls(1, 20_000), answered("看完了。", 250_000), calls(2, 250_500), answered("也看完了。", 250_900)}}
		s := atDesk(t, d, nil, func(c *Config) {
			window(300_000, 0)(c)
			c.AutoCompact.Idle = compact.BeforeGone
		})
		same(t, "a turn", idles(hears(t, s, "把 a 看一遍")), []string{"request 1", "request 2", "begun"})
		no := "dropped: " + (&codexapi.APIError{StatusCode: 400, Message: "no"}).Error()
		same(t, "after half an hour", idles(away(t, s, 26*time.Minute)), []string{no, "begun", no})
		s.ahead.mu.Lock()
		s.ahead.last = 0 // as if that had been the first
		s.ahead.mu.Unlock()
		same(t, "the next turn", idles(hears(t, s, "把 b 看一遍")), []string{"request 1", "request 2", "begun"})
		time.Sleep(time.Second) // it has been asked for
		synctest.Wait()
	})
}

// TestIdlePrewarm: a warmup is sent once somebody begins to type. If they are back in time, it is
// of the conversation as it is, for that is what the turn goes on from. If they are not, there is
// nothing to warm up: the turn goes on from the summary.
func TestIdlePrewarm(t *testing.T) {
	for name, tt := range map[string]struct {
		away time.Duration
		warm int
		want []string
	}{
		"in time":  {40 * time.Minute, 1, []string{"request 1"}},
		"too late": {10 * time.Hour, 0, []string{"put in, 1 after it", "request 1"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{answered("是。", 6_000)}}
				var m *warming
				s := atRest(t, d, func(c *Config) {
					m = &warming{Model: c.Engine.Model.(*modeltest.Model)}
					c.Engine.Model = m
				})
				away(t, s, tt.away)
				submit(t, s, Prewarm{})
				synctest.Wait()
				if got := m.warmed(); len(got) != tt.warm || tt.warm > 0 && !isPrefix(d.asked[1].Input, got[0].Input) {
					t.Errorf("%d warmups", len(got))
				}
				same(t, "back", idles(hears(t, s, "a 是配置吗？")), tt.want)
			})
		})
	}
}

// TestIdleCompact: who asks for a summary has the one there is, if little came since; else one is
// written of all there is.
func TestIdleCompact(t *testing.T) {
	for name, tt := range map[string]struct {
		said string
		want []string
	}{
		"little came since": {"有三处要改。", []string{"put in, 3 after it"}},
		"a lot did":         {strings.Repeat("改了 main.go 的一行。", 10_000), []string{"request 1", "dropped: " + errOvertaken.Error(), "compacted"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{answered(tt.said, 200_900)}}
				if len(tt.want) > 1 {
					d.sums = append(d.sums, cached(sums(0), 201_000))
				}
				s := atRest(t, d, nil)
				away(t, s, 26*time.Minute)
				hears(t, s, "a 是配置吗？")
				evs, done := compactNow(t, s, "")
				if done.Err != nil {
					t.Fatal(done.Err)
				}
				same(t, "asked for", idles(evs), tt.want)
			})
		})
	}
}

// TestIdleSwitched: whoever is back goes on with another model, which has nothing of the
// conversation in its cache, whenever that is: it goes on from what the one before wrote.
func TestIdleSwitched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{answered("是。", 6_000)}}
		s := atRest(t, d, nil)
		away(t, s, 26*time.Minute)
		switchTo(t, s, "gpt-6.2-sol")
		evs := hears(t, s, "a 是配置吗？")
		same(t, "back", idles(evs), []string{"put in, 1 after it", "request 1"})
		if a := which(t, of[engine.Compacted](evs), 0).Ahead; a == nil || a.By != "gpt-6-luna" || !a.Cold {
			t.Errorf("%+v", a)
		}
	})
}

// TestIdleTwelve: with what is kept for twelve hours there is time until shortly before those
// are over: to read it once more does not begin them anew.
func TestIdleTwelve(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}}
		s := atRest(t, d, func(c *Config) { c.Engine.CacheTTL = promptcache.TTL12h })
		same(t, "after eleven hours", idles(away(t, s, 11*time.Hour+54*time.Minute)), nil)
		evs := away(t, s, 2*time.Minute)
		same(t, "then", idles(evs), []string{"begun", "there"})
		if look := which(t, of[engine.IdleLook](evs), 0); look.Left != compact.BeforeGone {
			t.Errorf("it saw %+v", look)
		}
	})
}

// TestIdleClosed: the session is closed while it is being written. Nothing goes on, and what it was
// billed is in the file.
func TestIdleClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300).Hold(0, g)}}
		s := atRest(t, d, nil)
		same(t, "after 26 minutes", idles(away(t, s, 26*time.Minute)), []string{"begun"})
		path := s.rec.Path()
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := paidFor(t, s.id, path); !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "compact_idle") }) {
			t.Errorf("paid for %q", got)
		}
	})
}

// TestIdleForNothing: much of a conversation are outputs of long ago. Those are made shorter for
// nothing once the server has dropped it, and the model can look them up again. So they are no
// reason for a summary, nor to put in the one there is, if that saves little more.
func TestIdleForNothing(t *testing.T) {
	pages := func(n int, p model.Prompt) modeltest.Reply {
		if asksToSum(p) {
			return sums(50_000)
		}
		r := looksUp(n, p)
		return r.Completing(func(c *codexapi.Completed) { c.Usage.InputTokensDetails.CacheWriteTokens = c.Usage.InputTokens })
	}
	start := func(t *testing.T) *Session {
		s, _, _ := archive(t, pages, window(1_000_000, 0), func(c *Config) { c.AutoCompact.Idle = compact.BeforeGone })
		next(t, s)
		return s
	}
	synctest.Test(t, func(t *testing.T) {
		s := start(t)
		hears(t, s, "140") // in the middle: how much it is depends on how long the paths are
		evs := away(t, s, 26*time.Minute)
		same(t, "after 26 minutes", idles(evs), []string{"not: too little to save"})
		look := which(t, of[engine.IdleLook](evs), 0)
		if all := look.Bet; all.Without > all.Kept*9/10 {
			t.Errorf("it saw %+v", look)
		} else if all.Without = all.Kept; !all.Worth() {
			t.Errorf("it is too little in any case: %+v", look)
		}
		away(t, s, time.Hour)
		if evs := hears(t, s, "0"); len(of[engine.Shortened](evs)) != 1 {
			t.Errorf("%q", happened(evs))
		}
	})
	for name, tt := range map[string]struct {
		cost      float64 // of the one there is; 0: as it is
		put, made int
	}{
		"it saves more":        {0, 1, 0},
		"it saves hardly more": {1e6, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := start(t)
				hears(t, s, "250")
				same(t, "after 26 minutes", idles(away(t, s, 26*time.Minute)), []string{"begun", "there"})
				if d := s.ahead.of(s.window); d != nil && tt.cost > 0 {
					d.cost = tt.cost
				}
				away(t, s, time.Hour)
				evs := hears(t, s, "0")
				if put, made := len(of[engine.Compacted](evs)), len(of[engine.Shortened](evs)); put != tt.put || made != tt.made {
					t.Errorf("%d put in, %d made shorter: %q", put, made, happened(evs))
				}
			})
		})
	}
}

// TestIdleInTurn: a tool runs for an hour, in the middle of a turn, and the server has dropped the
// conversation by then. There is a summary from before: the turn goes on from that.
func TestIdleInTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 200_300)}, turns: []modeltest.Reply{calls(2, 200_200), answered("全过了。", 6_000)}}
		s := atRest(t, d, func(c *Config) {
			run := c.Engine.RunTool
			c.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
				if call.CallID == "call_2" {
					time.Sleep(time.Hour)
				}
				return run(ctx, call)
			}
		})
		away(t, s, 26*time.Minute)
		start, err := s.StartTurn(t.Context(), "把测试全跑一遍")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		same(t, "the turn", idles(toEnd(t, s, start.TurnID)), []string{"request 1", "put in, 4 after it", "request 2"})
	})
}

// TestAheadCold: a tool runs for so long, near the line, that the server has dropped the
// conversation by then. The summary for the line is not begun beside the turn's next request, for
// both would be paid in full, but once that has its reply.
func TestAheadCold(t *testing.T) {
	for long, want := range map[time.Duration][]string{
		29 * time.Minute: {"request 1", "request 2", "begun", "request 3", "request 4"},
		31 * time.Minute: {"request 1", "request 2", "request 3", "begun", "request 4"},
	} {
		t.Run(long.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), 1_900).Hold(0, modeltest.NewGate())},
					turns: []modeltest.Reply{fresh(step(1, 1_000), 1_000), calls(2, 1_850), calls(3, 1_900), answered("好了。", 1_950)}}
				s := atDesk(t, d, map[string]func(*Session){"call_2": func(*Session) { time.Sleep(long) }}, nil)
				start, err := s.StartTurn(t.Context(), "把测试全跑一遍")
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Hour)
				same(t, "the turn", aheads(toEnd(t, s, start.TurnID)), want)
			})
		})
	}
}
