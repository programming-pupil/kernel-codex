package codemode_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// Lesson 72: setTimeout, clearTimeout, yield_control.

// TestTimers: functions run when their time has come, in that order, and
// never while the script does something else; the script waits for them only
// if it says so.
func TestTimers(t *testing.T) {
	const wait = `const wait = ms => new Promise(r => setTimeout(r, ms)); `
	for _, tc := range []struct {
		src, want, err string
		took           time.Duration
	}{
		{wait + `text(1); await wait(90_000); text(2)`, "1\n2", "", 90 * time.Second},
		{wait + `setTimeout(() => text("b"), 20); setTimeout(() => text("a"), 10); setTimeout((x, y) => text(x + y), 5, "x", "y"); await wait(30)`, "xy\na\nb", "", 30 * time.Millisecond},
		{wait + `await Promise.all([wait(1000), wait(3000), tools.slow("2s")])`, "", "", 3 * time.Second},
		// Set, and not waited for: the script is over without it.
		{`setTimeout(() => text("never"), 3_600_000); text("done")`, "done", "", 0},
		{`const id = setTimeout(() => text("never"), 10); clearTimeout(id); clearTimeout(id); clearTimeout(); clearTimeout(99); ` + wait + `await wait(20)`, "", "", 20 * time.Millisecond},
		// Its time comes while the script is busy with the reply that came
		// before: taken back then, it does not run.
		{wait + `const a = setTimeout(() => text("never"), 1000); tools.slow("1s"); setTimeout(() => clearTimeout(a), 999); await wait(1001)`, "", "", 1001 * time.Millisecond},
		// The same, its time come long before: a function that takes that long
		// is one that calls a tool whose Call does.
		{wait + `setTimeout(() => { tools.held(); clearTimeout(b) }, 10); const b = setTimeout(() => text("never"), 20); await wait(100)`, "", "", 100 * time.Millisecond},
		{wait + `for (const ms of [NaN, -5, "x", undefined, null, 0.9]) await wait(ms); text("at once")`, "at once", "", 0},
		{wait + `await Promise.race([wait(1), wait(Infinity)])`, "", "", time.Millisecond},
		// A function that throws, with nobody to catch it, is the script's end.
		{wait + "setTimeout(() => {\n  nothing() }, 10); try { await wait(20) } catch { text('caught') }", "", "ReferenceError: nothing is not defined\n    at line 2, column 10", 10 * time.Millisecond},
		{`setTimeout("text(1)", 10)`, "", "TypeError: setTimeout takes a function: setTimeout(() => {...}, ms)", 0},
		{`try { for (let i = 0; i < 1001; i++) setTimeout(() => {}, 10) } catch (e) { text(e.message) }`, "setTimeout: a script has 1000 timers at a time at most", "", 0},
		{wait + `for (let i = 0; i < 3000; i++) await wait(1); text("one after the other, as many as you like")`, "one after the other, as many as you like", "", 3 * time.Second},
	} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			out := codemode.Run(t.Context(), codemode.Script{Source: tc.src, Tools: []codemode.Tool{slow, held}})
			said := ""
			if out.Err != nil {
				said = out.Err.Error()
			}
			if got := shown(out); got != tc.want || !strings.HasPrefix(said, tc.err) || (tc.err == "") != (said == "") || time.Since(start) != tc.took {
				t.Errorf("%s\nshowed %q, %v, after %v; want %q, %q, %v", tc.src, got, out.Err, time.Since(start), tc.want, tc.err, tc.took)
			}
		})
	}
}

// held is a tool that has the script wait for 50 ms, awaited or not.
var held = codemode.Tool{Name: "held", Call: func(context.Context, string) func() codemode.Reply {
	time.Sleep(50 * time.Millisecond)
	return func() codemode.Reply { return codemode.Reply{} }
}}

// TestTimersStop: a script that waits for a timer stops like one that waits
// for a call.
func TestTimersStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		start := time.Now()
		out := codemode.Run(ctx, codemode.Script{Source: `await new Promise(r => setTimeout(r, 3_600_000)); text("never")`})
		if len(out.Shown) > 0 || !errors.Is(out.Err, context.DeadlineExceeded) || time.Since(start) != time.Minute {
			t.Errorf("%q, %v after %v", shown(out), out.Err, time.Since(start))
		}
	})
}

// TestTimersLetGo: a timer that nobody waited for does not hold on to what
// its function knows, the whole script, till its time comes.
func TestTimersLetGo(t *testing.T) {
	inUse := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := inUse()
	for range 3 {
		out := codemode.Run(t.Context(), codemode.Script{Source: `const rows = new Array(1000000).fill(1); setTimeout(() => text(rows.length), 86400000)`,
			Limits: codemode.Limits{Busy: time.Minute}})
		if out.Err != nil {
			t.Fatal(out.Err)
		}
	}
	if now := inUse(); now > before+(20<<20) {
		t.Errorf("%d MB more in use than before three scripts that are over", (now-before)>>20)
	}
}

// TestYieldControl: a script that asks to be looked at is, at once, and goes
// on; if nobody is waiting, the next who comes to looks at once. Asked for
// three times, or looked at in the meantime, it is one time, or none.
func TestYieldControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: `
			await tools.slow("1s"); text("one"); text("two"); yield_control();
			await tools.slow("1m"); text("three"); yield_control(); yield_control(); yield_control();
			await tools.slow("1h"); text("four")`})
		at := func(want string, wantOver bool, after time.Duration) {
			t.Helper()
			got, _, over := look(t, c, 10*time.Second)
			if got != want || over != wantOver || time.Since(start) != after {
				t.Errorf("%q, over %v, after %v; want %q, %v, %v", got, over, time.Since(start), want, wantOver, after)
			}
		}
		at("one\ntwo", false, time.Second)
		at("", false, 11*time.Second)
		time.Sleep(10 * time.Minute) // "three" meanwhile
		at("three", false, 10*time.Minute+11*time.Second)
		at("", false, 10*time.Minute+21*time.Second)
		time.Sleep(time.Hour)
		at("four", true, 70*time.Minute+21*time.Second)
	})
	synctest.Test(t, func(t *testing.T) { // taken before the wait: nothing is left to be looked at for
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: `text(1); yield_control(); await tools.slow("1h")`})
		synctest.Wait()
		if out, _ := c.Take(); shown(out) != "1" {
			t.Errorf("showed %q", shown(out))
		}
		start := time.Now()
		if got, _, _ := look(t, c, 10*time.Second); got != "" || time.Since(start) != 10*time.Second {
			t.Errorf("%q after %v: looked at for what had been taken", got, time.Since(start))
		}
		c.Stop(context.Canceled)
		<-c.Over()
	})
}

// TestMemoryWhileItWaits: what the program takes while a script waits is
// not the script's.
func TestMemoryWhileItWaits(t *testing.T) {
	var theirs []byte
	hog := codemode.Tool{Name: "hog", Call: func(context.Context, string) func() codemode.Reply {
		return func() codemode.Reply {
			time.Sleep(300 * time.Millisecond) // the script waits by then
			theirs = make([]byte, 100<<20)
			return codemode.Reply{}
		}
	}}
	busy := `const end = Date.now() + 200; while (Date.now() < end);`
	out := codemode.Run(t.Context(), codemode.Script{Source: busy + " await tools.hog(); const more = Date.now() + 200; while (Date.now() < more);",
		Tools: []codemode.Tool{hog}, Limits: codemode.Limits{Memory: 64 << 20}})
	if out.Err != nil {
		t.Error(out.Err)
	}
	runtime.KeepAlive(theirs)
}
