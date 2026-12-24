package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 72: calls that go on when the call that made them is over.

// day is a session, as far as the floor goes: turns that share one. Its
// tools take as many minutes as their arguments say: note runs alone, look
// beside others, stubborn alone and without listening to its ctx. script
// starts what the test gives it, and is over after its minutes; wait, over
// after its minutes too, is a call that needs no place on the floor.
type day struct {
	t      *testing.T
	floor  *engine.Floor
	script func(ctx context.Context) // run by script, in a goroutine of its own
	start  time.Time
	mu     sync.Mutex
	log    []string // what was told of the calls, a line each, with the minute
}

func newDay(t *testing.T, script func(ctx context.Context)) *day {
	return &day{t: t, floor: engine.NewFloor(), script: script, start: time.Now()}
}

// turn runs turn n, whose model makes calls, then answers.
func (d *day) turn(n int, ctx context.Context, calls ...codexapi.Item) error {
	d.t.Helper()
	replies := []modeltest.Reply{modeltest.Calls(calls...)}
	if _, stopped := ctx.Deadline(); !stopped {
		replies = append(replies, modeltest.Answer("好了。"))
	}
	cfg, _ := newTurn(modeltest.New(d.t, replies...))
	cfg.Floor = d.floor
	cfg.Parallel = func(tool string) bool { return tool == "look" }
	cfg.MakesCalls = func(tool string) bool { return tool == "script" || tool == "wait" }
	cfg.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
		if call.Name == "script" {
			go d.script(engine.Outlive(ctx))
		}
		var minutes int
		_, _ = fmt.Sscan(call.Arguments, &minutes)
		stopped := ctx.Done()
		if call.Name == "stubborn" {
			stopped = nil
		}
		select {
		case <-time.After(time.Duration(minutes) * time.Minute):
			return codexapi.Result{Text: "ok"}, true
		case <-stopped:
			return codexapi.Result{Text: "gave up"}, false
		}
	}
	at := func(format string, args ...any) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.log = append(d.log, fmt.Sprintf("%d turn %d ", int(time.Since(d.start).Minutes()), n)+fmt.Sprintf(format, args...))
	}
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.ToolStarted:
			at("%s %s", ev.Call.CallID, ev.Call.Name)
		case engine.ToolDone:
			at("%s: %s", ev.Call.CallID, ev.Output)
		}
	}
	_, err := engine.RunTurn(ctx, cfg, newHistory(), "开始")
	at("over")
	return err
}

// is checks what was told so far.
func (d *day) is(want ...string) {
	d.t.Helper()
	same(d.t, d.told(), want...)
}

// told is what was told so far.
func (d *day) told() []string {
	synctest.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.log)
}

// TestOutlive: a script goes on after the call that started it, and after
// its turn, which does not wait for it. What it calls is told of as the
// first turn's; what runs as the turn ends runs on, and the next call starts
// with the next turn, not before.
func TestOutlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var said []string
		d := newDay(t, func(ctx context.Context) {
			for range 3 {
				r, ok := ask(ctx, "look", 3)()
				said = append(said, fmt.Sprint(r.Text, ok))
			}
		})
		if err := d.turn(1, t.Context(), modeltest.Call("a", "script", "1"), modeltest.Call("b", "look", "3")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(96 * time.Minute)
		first := []string{"0 turn 1 a script", "0 turn 1 a-1 look", "1 turn 1 a: ok", "1 turn 1 b look",
			"3 turn 1 a-1: ok", "3 turn 1 a-2 look", "4 turn 1 b: ok", "4 turn 1 over", "6 turn 1 a-2: ok"}
		d.is(first...)
		if err := d.turn(2, t.Context(), modeltest.Call("c", "look", "1")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		d.is(append(first, "100 turn 1 a-3 look", "100 turn 2 c look", "101 turn 2 c: ok", "101 turn 2 over", "103 turn 1 a-3: ok")...)
		if got := strings.Join(said, " "); got != "oktrue oktrue oktrue" {
			t.Errorf("the script heard %s", got)
		}
	})
}

// TestFloorShared: a call that runs alone does so whoever made it: the
// model's waits for the script's that run, and holds back those to come;
// the script's waits for the model's, and holds back none of the model's
// that need not wait for it.
func TestFloorShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDay(t, func(ctx context.Context) {
			ask(ctx, "look", 5)
			time.Sleep(2 * time.Minute)
			ask(ctx, "look", 2)
			ask(ctx, "note", 1)
		})
		err := d.turn(1, t.Context(), modeltest.Call("a", "script", "1"), modeltest.Call("b", "note", "2"), modeltest.Call("c", "look", "3"), modeltest.Call("d", "look", "1"))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		d.is("0 turn 1 a script", "0 turn 1 a-1 look", "1 turn 1 a: ok",
			"5 turn 1 a-1: ok", "5 turn 1 b note", "7 turn 1 b: ok", // b waited for a-1, and a-2 for b
			"7 turn 1 a-2 look", "7 turn 1 c look", "7 turn 1 d look",
			"8 turn 1 d: ok", "9 turn 1 a-2: ok", "10 turn 1 c: ok",
			"10 turn 1 a-3 note", "10 turn 1 over", "11 turn 1 a-3: ok")
	})
}

// TestFloorModelFirst: a script has twenty calls to make. One of the
// model's that runs alone waits for the eight that run, not for the rest.
func TestFloorModelFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDay(t, func(ctx context.Context) {
			for range 20 {
				ask(ctx, "look", 5)
			}
		})
		if err := d.turn(1, t.Context(), modeltest.Call("a", "script", "1"), modeltest.Call("b", "note", "1"), modeltest.Call("c", "wait", "20")); err != nil {
			t.Fatal(err)
		}
		running := 0
		for _, line := range d.told() {
			switch {
			case strings.HasSuffix(line, " look"):
				running++
			case strings.Contains(line, " a-"):
				running--
			case strings.HasSuffix(line, "b note") && (line != "5 turn 1 b note" || running != 0):
				t.Errorf("%s, with %d running beside it", line, running)
			}
			if running > engine.NestedAtOnce {
				t.Errorf("%s: %d at once", line, running)
			}
		}
		if n := strings.Count(strings.Join(d.told(), "\n"), " look"); n != 20 {
			t.Errorf("%d calls ran, want 20", n)
		}
	})
}

// TestFloorWaits: a call that waits for a script's calls (MakesCalls) needs
// no place, or one that runs alone would never start, and both wait.
func TestFloorWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDay(t, func(ctx context.Context) { ask(ctx, "look", 2)(); ask(ctx, "note", 1)(); ask(ctx, "note", 1)() })
		if err := d.turn(1, t.Context(), modeltest.Call("a", "script", "1"), modeltest.Call("b", "wait", "5"), modeltest.Call("c", "wait", "1")); err != nil {
			t.Fatal(err)
		}
		d.is("0 turn 1 a script", "0 turn 1 a-1 look", "1 turn 1 a: ok", "1 turn 1 b wait", "2 turn 1 a-1: ok", "2 turn 1 a-2 note", "3 turn 1 a-2: ok",
			"3 turn 1 a-3 note", "4 turn 1 a-3: ok", "6 turn 1 b: ok", "6 turn 1 c wait", "7 turn 1 c: ok", "7 turn 1 over")
	})
}

// TestOutliveStopped: whoever started the script ends it between turns. The
// call that runs is told to be over, and one that waits for the next turn
// hears at once that it will never start.
func TestOutliveStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stop := make(chan struct{})
		heard := make(chan string, 2)
		d := newDay(t, func(ctx context.Context) {
			ctx, cancel := context.WithCancel(ctx)
			go func() { <-stop; cancel() }()
			long, late := ask(ctx, "note", 60), ask(ctx, "note", 1)
			r, _ := long()
			heard <- r.Text
			r, _ = late()
			heard <- r.Text
		})
		if err := d.turn(1, t.Context(), modeltest.Call("a", "script", "1")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(9 * time.Minute)
		close(stop)
		synctest.Wait()
		if first, second := <-heard, <-heard; first != "gave up" && first != "aborted by user after 600.0s" || second != "aborted before dispatch" {
			t.Errorf("the script heard %q, %q", first, second)
		}
		told := d.told()
		if len(told) != 5 || !strings.HasPrefix(told[4], "10 turn 1 a-1: ") {
			t.Fatalf("told of\n%s", strings.Join(told, "\n"))
		}
		if err := d.turn(2, t.Context(), modeltest.Call("b", "note", "1")); err != nil { // the floor is free
			t.Fatal(err)
		}
		d.is(append(told, "10 turn 2 b note", "11 turn 2 b: ok", "11 turn 2 over")...)
	})
}

// TestFloorAfterStop: the user stops a turn. A call of the model's that
// waited for the floor never ran, and says so; one left behind, still
// running, does not keep the next turn off the floor.
func TestFloorAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDay(t, func(ctx context.Context) { ask(ctx, "look", 10) })
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		if err := d.turn(1, ctx, modeltest.Call("a", "script", "1"), modeltest.Call("b", "note", "1")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		d.is("0 turn 1 a script", "0 turn 1 a-1 look", "1 turn 1 a: ok", "5 turn 1 over") // b never started
		time.Sleep(10 * time.Minute)
		before := d.told()
		ctx, cancel = context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		if err := d.turn(2, ctx, modeltest.Call("c", "stubborn", "60")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if err := d.turn(3, t.Context(), modeltest.Call("d", "note", "1")); err != nil {
			t.Fatal(err)
		}
		d.is(append(before, "15 turn 2 c stubborn", "20 turn 2 c: aborted by user after 300.0s", "20 turn 2 over", "20 turn 3 d note", "21 turn 3 d: ok", "21 turn 3 over")...)
		time.Sleep(time.Hour) // stubborn's goroutine ends in the bubble
	})
}
