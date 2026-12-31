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
