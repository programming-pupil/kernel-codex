package pluginhost

import (
	"math/rand/v2"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Two things that happen at the same moment: the clock of these tests stands
// still until every goroutine waits, so both are there when somebody looks,
// and which is seen first is up to the scheduler. Each is tried many times,
// and either way has to make sense.

func manyTimes(t *testing.T, f func(t *testing.T)) {
	for range 100 {
		synctest.Test(t, f)
		if t.Failed() {
			return
		}
	}
}

// TestAnswerInTheLastMoment: an answer that comes just before the time is up
// counts; one that comes as it is up may count or not, but there is one line
// for the question, and the next question is answered.
func TestAnswerInTheLastMoment(t *testing.T) {
	const inTime, late = "p: slow\np: fast", "p: ! it did not answer within 1s, and was ended\np: fast"
	for _, early := range []time.Duration{1, 0} {
		manyTimes(t, func(t *testing.T) {
			starts := 0
			h, s := one(opens(&starts, func(f *fake) {
				f.says(hello)
				for {
					m, ok := f.asked()
					if !ok {
						return
					}
					if m.State.Model == "slow" {
						time.Sleep(DefaultLimits.Answer - early)
					}
					f.answer(m.ID, m.State.Model)
				}
			}))
			h.Update(State{Model: "slow"})
			h.Settle(time.Minute)
			h.Update(State{Model: "fast"})
			if busy := h.Settle(time.Minute); busy != nil {
				t.Error("not done after a minute")
			}
			h.Close()
			if got := s.String(); got != inTime && (early > 0 || got != late) {
				t.Errorf("%v early, shown:\n%s", early, s)
			}
		})
	}
}

// TestSaidCounts: what a plugin has said is there, and so is a reason to end
// it. What it has said counts, every time; a select of the two would take one
// or the other.
func TestSaidCounts(t *testing.T) {
	for _, name := range []string{"too much memory", "it has ended"} {
		manyTimes(t, func(t *testing.T) {
			yes := make(chan struct{})
			close(yes)
			c := &conversation{process: &process{stop: func(time.Duration) {}}, heard: make(chan heard)}
			if name == "it has ended" {
				c.exited = yes
			} else {
				c.over = yes
			}
			go func() { c.heard <- heard{message: message{ID: 7}} }()
			synctest.Wait()
			r := &runner{Host: &Host{limits: DefaultLimits}, c: c}
			if m, err := r.hear(time.Minute, nil); err != nil || m.ID != 7 {
				t.Fatalf("%s: %+v, %v", name, m, err)
			}
		})
	}
}

// TestAskedAsItDies: a new state comes as the plugin ends by itself. That is
// said once, and does not leave the state without a line for good.
func TestAskedAsItDies(t *testing.T) {
	manyTimes(t, func(t *testing.T) {
		starts := 0
		h, s := one(opens(&starts, func(f *fake) {
			f.says(hello)
			m, _ := f.asked()
			f.answer(m.ID, m.State.Model)
			if starts == 1 {
				time.Sleep(time.Second) // and then it is gone
				return
			}
			f.asked()
		}))
		h.Update(State{Model: "one"})
		h.Settle(time.Minute)
		time.Sleep(time.Second)
		h.Update(State{Model: "two"})
		if busy := h.Settle(time.Minute); busy != nil {
			t.Error("not done after a minute")
		}
		h.Close()
		switch s.String() {
		case "p: one\np: ! it ended: exit status 1\np: two":
		case "p: one\np: ! it ended: exit status 1": // over the question: it is the answer to it
		default:
			t.Errorf("shown:\n%s", s)
		}
	})
}

// TestClosedAtAnyMoment: whatever it is at, once Close has returned there is
// no plugin, and nothing is said. A goroutine that is left would hang the
// test.
func TestClosedAtAnyMoment(t *testing.T) {
	manyTimes(t, func(t *testing.T) {
		starts, gone := 0, 0
		h, s := one(opens(&starts, func(f *fake) {
			defer func() { gone++ }()
			time.Sleep(10 * time.Millisecond)
			f.says(hello)
			for {
				m, ok := f.asked()
				if !ok {
					return
				}
				time.Sleep(10 * time.Millisecond)
				f.answer(m.ID, m.State.Model)
			}
		}))
		go func() {
			for _, m := range []string{"a", "b", "c", "d"} {
				h.Update(State{Model: m})
				time.Sleep(10 * time.Millisecond)
			}
		}()
		time.Sleep(time.Duration(rand.IntN(8)) * 10 * time.Millisecond)
		h.Close()
		synctest.Wait()
		shown := s.String()
		time.Sleep(time.Minute)
		if starts != gone || s.String() != shown || strings.Contains(shown, "!") {
			t.Errorf("started %d, gone %d, shown:\n%s", starts, gone, s)
		}
	})
}

// TestTwoReasons: too much memory and too little time, at once: one of them
// is said.
func TestTwoReasons(t *testing.T) {
	manyTimes(t, func(t *testing.T) {
		starts := 0
		h, s := one(opens(&starts, func(f *fake) {
			f.says(hello)
			f.asked()
			time.Sleep(DefaultLimits.Answer - tick)
			f.memory.Store(1 << 40)
			<-f.killed
		}))
		h.Update(State{})
		h.Settle(time.Minute)
		h.Close()
		if got := s.String(); strings.Count(got, "!") != 1 {
			t.Errorf("shown:\n%s", got)
		}
	})
}
