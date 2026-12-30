package quota_test

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/quota"
)

// account is a server's side of it: five hours that begin with the first
// request after the last ones ended, and fill up.
type account struct {
	r     *rand.Rand
	used  float64
	ends  time.Time
	index int // which five hours these are
}

// at has the account be used, by anybody, up to now. Now and then the five
// hours start over before their end: somebody paid for that.
func (a *account) at(now time.Time) {
	early := a.r.IntN(30) == 0 && a.ends.Sub(now) < 5*time.Hour-15*time.Minute
	if !now.Before(a.ends) || early {
		a.used, a.ends, a.index = 0, now.Add(5*time.Hour).Truncate(time.Second), a.index+1
	}
	a.used = min(100, a.used+a.r.Float64()*[]float64{0.5, 3, 20}[a.r.IntN(3)])
}

// reply is what one said, and when: by the clock of the server, which is right.
type reply struct {
	asked, made, got time.Time
	heard            codexapi.Heard
	used             float64
	index            int
	ends             time.Time
	silent           bool // of limits
}

// TestWalk goes through many days of requests at random: answers that come in
// another order than they were asked, or say nothing of limits, or have no
// Date; a computer whose clock is wrong by hours; two processes. The model
// server knows how it was. At each step what a user is shown must be the last
// that the server said, of what has arrived; never today's number once it is a
// quarter of an hour old, or its window is over; and each level is told of once
// in five hours, and not left out.
func TestWalk(t *testing.T) {
	t.Run("one process", func(t *testing.T) {
		for seed := range uint64(300) {
			walk(t, seed, quota.NewKeeper())
		}
	})
	t.Run("two processes", func(t *testing.T) {
		for seed := range uint64(20) {
			path := filepath.Join(t.TempDir(), quota.File)
			walk(t, seed, quota.Open(path, "a"), quota.Open(path, "a"))
		}
	})
}

func walk(t *testing.T, seed uint64, ks ...*quota.Keeper) {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, 90))
	start := time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC)
	wrong := []time.Duration{0, 0, 2 * time.Hour, -2 * time.Hour, 30 * time.Second}[r.IntN(5)] // this computer's clock
	server := &account{r: r}
	seconds := func(most int) time.Duration { return time.Duration(r.Int64N(int64(most) * int64(time.Second))) }

	// What is asked, in the order the server answers.
	replies := []reply{{asked: start, made: start, got: start, silent: true}} // a handshake: each process begins with one
	for now := start; len(replies) < 60; {
		now = now.Add(seconds([]int{5, 60, 1200, 4 * 3600}[r.IntN(4)]))
		server.at(now)
		replies = append(replies, reply{asked: now.Add(-seconds(20)), made: now, got: now.Add(seconds(20)),
			used: float64(int(server.used*10)) / 10, index: server.index, ends: server.ends, silent: r.IntN(6) == 0})
	}
	for i := range replies {
		p := &replies[i]
		p.heard = codexapi.Heard{Asked: p.asked.Add(wrong), Got: p.got.Add(wrong), Header: http.Header{}}
		if i == 0 || r.IntN(3) > 0 {
			p.heard.Header.Set("Date", p.made.Format(http.TimeFormat))
		}
		if !p.silent {
			p.heard.Header.Set("x-codex-primary-used-percent", strconv.FormatFloat(p.used, 'f', -1, 64))
			p.heard.Header.Set("x-codex-primary-window-minutes", "300")
			p.heard.Header.Set("x-codex-primary-reset-at", strconv.FormatInt(p.ends.Unix(), 10))
		}
	}
	arrived := slices.Clone(replies[1:])
	slices.SortStableFunc(arrived, func(a, b reply) int { return a.got.Compare(b.got) })
	arrived = append(replies[:1:1], arrived...)

	told := map[string]int{}
	var last reply // the last that the server said, of what has arrived
	for _, k := range ks {
		defer k.Watch(func(n quota.Notice) { told[fmt.Sprint(last.index, " ", n.Window.Told)]++ })()
	}
	for i, p := range arrived {
		switch {
		case p.silent:
		case last.made.IsZero() || p.made.After(last.made):
			last = p
		case p.used == last.used && p.index == last.index:
			last.got = p.got // said before, and here later: the same number, heard again
		}
		if i == 0 {
			for _, k := range ks {
				k.Heard(p.heard)
			}
			continue
		}
		ks[r.IntN(len(ks))].Heard(p.heard)
		if last.made.IsZero() {
			continue
		}
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("seed %d, reply %d, %s:\n%s", seed, i, p.got.Format(time.TimeOnly), fmt.Sprintf(format, args...))
		}
		// Look at once, and then whenever, until the next reply comes.
		next := p.got.Add(6 * time.Hour)
		if i+1 < len(arrived) {
			next = arrived[i+1].got
		}
		for _, now := range []time.Time{p.got, p.got.Add(time.Duration(r.Int64N(int64(next.Sub(p.got) + 1))))} {
			gs := ks[r.IntN(len(ks))].Groups()
			over := now.Sub(last.ends) // how long the window has been over
			if len(gs) == 0 || gs[0].Primary == nil {
				if over < -time.Minute {
					fail("shows nothing, and %.1f was said", last.used)
				}
				continue
			}
			w := gs[0].Primary
			if w.Used != last.used {
				fail("shows %.1f, and the last that was said is %.1f", w.Used, last.used)
			}
			switch state, age := w.State(now.Add(wrong)), now.Sub(last.got); {
			case over.Abs() < time.Minute: // the clock is not known better than that
			case over > 0 != (state == quota.Over):
				fail("the window ended %v ago, and it is %v", over, state)
			case over < 0 && age > quota.StaleAfter && state != quota.Old:
				fail("%v old, and it is %v", age, state)
			case state == quota.Fresh && w.Told < due(w.Used):
				fail("%.1f, and the user knows of %d", w.Used, w.Told)
			}
		}
	}
	for what, n := range told {
		if n != 1 {
			t.Fatalf("seed %d: %s: told %d times", seed, what, n)
		}
	}
}

// due is the level a user is to know of.
func due(used float64) int {
	for _, l := range []int{95, 90, 75, 50} {
		if used >= float64(l) {
			return l
		}
	}
	return 0
}
