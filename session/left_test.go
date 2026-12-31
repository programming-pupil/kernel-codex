package session

import (
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 99, of what Lesson 96 left open. A turn that does not stop in time is left
// behind, and has no history from then on (permit): it reads none at all. One that had
// counted how much of it is what, and cut what it read by that, took all of kcodex down
// with it.

// TestLeftBehindAnywhere: a turn that makes the conversation short is stopped, and does not
// hear of it in time: once for each time that it is about to ask for its permit, which it
// does for all it reads and writes. Nothing comes of it afterwards, no event, no item, no
// line in the file, no file, no request, and the next turn is as any.
func TestLeftBehindAnywhere(t *testing.T) {
	for _, tt := range []struct {
		name string
		// ready is a session that has a conversation, its file, how many requests came so
		// far, and what starts the turn.
		ready func(*testing.T) (s *Session, path string, asked func() int, start func() string)
	}{
		{"before a turn", func(t *testing.T) (*Session, string, func() int, func() string) {
			line := int64(0)
			s, path, srv := lined(t, &line, 0)
			hears(t, s, "查一个")
			line = 3_000
			return s, path, func() int { return len(srv.got) }, asks(t, s, "第二件")
		}},
		{"within a turn", func(t *testing.T) (*Session, string, func() int, func() string) {
			line := int64(0)
			s, path, srv := lined(t, &line, 0)
			hears(t, s, "查一个")
			line = 9_000
			return s, path, func() int { return len(srv.got) }, asks(t, s, "再查一个")
		}},
		{"after a turn", func(t *testing.T) (*Session, string, func() int, func() string) {
			line := int64(0)
			s, path, srv := lined(t, &line, 5)
			return s, path, func() int { return len(srv.got) }, asks(t, s, "查一个")
		}},
		{"refused", func(t *testing.T) (*Session, string, func() int, func() string) {
			line := int64(0)
			s, path, srv := lined(t, &line, 0)
			hears(t, s, "查一个")
			hears(t, s, "再查一个")
			srv.limit = 12_000
			return s, path, func() int { return len(srv.got) }, asks(t, s, "第三件")
		}},
		{"refused within a turn", func(t *testing.T) (*Session, string, func() int, func() string) {
			line := int64(0)
			s, path, srv := lined(t, &line, 0)
			hears(t, s, "查一个")
			srv.limit = 9_000
			return s, path, func() int { return len(srv.got) }, asks(t, s, "再查一个")
		}},
		{"by the model before", func(t *testing.T) (*Session, string, func() int, func() string) {
			pl := looked()
			s, path := at(t, pl, reads)
			turn(t, s, "看看")
			switchTo(t, s, "small")
			return s, path, func() int { return len(pl.asked) }, asks(t, s, "接着干")
		}},
		{"asked for", func(t *testing.T) (*Session, string, func() int, func() string) {
			line := int64(0)
			s, path, srv := lined(t, &line, 0)
			hears(t, s, "查一个")
			return s, path, func() int { return len(srv.got) }, asksToCompact(t, s)
		}},
		{"asked for, by the model before", func(t *testing.T) (*Session, string, func() int, func() string) {
			pl := looked()
			s, path := at(t, pl, reads)
			turn(t, s, "看看")
			switchTo(t, s, "small")
			return s, path, func() int { return len(pl.asked) }, asksToCompact(t, s)
		}},
		// Lesson 101: what is old gives way, and not all of it.
		{"what is old, before a turn", func(t *testing.T) (*Session, string, func() int, func() string) {
			s, m, path := archive(t, nil)
			hears(t, s, "4")
			time.Sleep(time.Hour)
			return s, path, func() int { return len(m.Prompts()) }, asks(t, s, "0")
		}},
		{"what is old, within a turn", func(t *testing.T) (*Session, string, func() int, func() string) {
			s, m, path := archive(t, nil)
			hears(t, s, "9") // with "8" it depends on how long the paths of the files are
			return s, path, func() int { return len(m.Prompts()) }, asks(t, s, "4")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := 1
			for left := true; left; n++ {
				synctest.Test(t, func(t *testing.T) {
					s, path, asked, start := tt.ready(t)
					left = leaveBehind(t, s, path, asked, start, n)
				})
				if t.Failed() {
					t.Fatalf("left behind before it asks for its permit for the %dth time", n)
				}
			}
			t.Logf("left behind at %d places", n-2) // the last of them was one too many
		})
	}
}

// lined is a session on a server that takes anything till it has a limit, with a window
// that is large enough for all of it, and a line that may change between turns; 0: none.
// Each turn looks something up, 6,000 tokens of it. after is AutoCompact.AfterTurn.
func lined(t *testing.T, line *int64, after int) (*Session, string, *strict) {
	t.Helper()
	srv := &strict{reply: asksFor(1)}
	s, path := against(t, srv, 6_000, func(c *Config) {
		c.Lookup = func(name string) models.Info {
			return models.Info{Slug: name, ContextWindow: 100_000, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: *line}
		}
		c.AutoCompact.AfterTurn = after
	})
	return s, path, srv
}

func asks(t *testing.T, s *Session, text string) func() string {
	return func() string {
		r, err := s.StartTurn(t.Context(), text)
		if err != nil {
			t.Fatal(err)
		}
		return r.TurnID
	}
}

func asksToCompact(t *testing.T, s *Session) func() string {
	return func() string {
		r, err := s.StartCompact(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		return r.TurnID
	}
}

// leaveBehind starts a turn, stops it the nth time it is about to ask for its permit, and
// lets it go on once it is left behind. false: it did not ask as often, and has made the
// conversation short.
func leaveBehind(t *testing.T, s *Session, path string, asked func() int, start func() string, n int) bool {
	t.Helper()
	stuck, letGo := make(chan struct{}), make(chan struct{})
	times := make(chan int, 1)
	times <- 0
	s.beforePermit = func() {
		i := <-times + 1
		times <- i
		if i == n {
			close(stuck)
			<-letGo
		}
	}
	id := start()
	synctest.Wait()
	select {
	case <-stuck:
	default:
		if evs := toEnd(t, s, id); len(of[engine.Compacted](evs))+len(of[engine.Shortened](evs)) == 0 {
			t.Error("the turn did not make the conversation short: it is here to do that")
		}
		return false
	}
	submit(t, s, Interrupt{})
	toEnd(t, s, id)
	items, requests := now(t, s), asked()
	_, file := fromFile(t, path)
	outputs := func() int { es, _ := os.ReadDir(s.outputs.Dir()); return len(es) }
	saved := outputs()
	close(letGo)
	synctest.Wait()
	if got := now(t, s); got != items {
		t.Errorf("left behind, it wrote the history:\n%s\nwas\n%s", got, items)
	}
	if _, got := fromFile(t, path); got != file {
		t.Errorf("left behind, it wrote the file:\n%s\nwas\n%s", got, file)
	}
	if got := outputs(); got != saved { // Lesson 101
		t.Errorf("left behind, it saved %d outputs that nobody was told of", got-saved)
	}
	if got := asked(); got != requests {
		t.Errorf("left behind, it sent %d requests", got-requests)
	}
	for then := asks(t, s, "还在吗")(); ; {
		ev := next(t, s)
		if ev.ID == id {
			t.Errorf("left behind, it says %+v", ev.Msg)
		}
		if done, over := ev.Msg.(TurnComplete); over && ev.ID == then {
			if done.Err != nil {
				t.Errorf("the next turn: %v", done.Err)
			}
			break
		}
	}
	return true
}
