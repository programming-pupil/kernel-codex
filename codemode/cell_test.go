package codemode_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// Lesson 72: a script that takes longer than whoever started it waits.

// look waits for c, d at most, and takes what is there: what was shown, the
// calls, whether it is over.
func look(t *testing.T, c *codemode.Cell, d time.Duration) (string, codemode.Outcome, bool) {
	t.Helper()
	c.Wait(t.Context(), d, nil)
	out, over := c.Take()
	return shown(out), out, over
}

// TestCellTakenInParts: what a script shows is taken as it comes, each part
// once; the calls are all there each time; the end is told with the last.
func TestCellTakenInParts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: `
			text("first");
			text(await tools.slow("15s"));
			text(await tools.slow("20s"));
			tools.slow("1m");
			throw "enough"`})
		for i, want := range []struct {
			shown, last string
			over        bool
			at          time.Duration
		}{
			{"first", "{slow false false true }", false, 10 * time.Second},
			{"done 15s", "{slow false false true }", false, 20 * time.Second},
			{"", "{slow false false true }", false, 30 * time.Second},
			{"done 20s", "{slow false false true }", false, 40 * time.Second}, // it waits for the last call
			{"", "{slow false false true }", false, 50 * time.Second},
		} {
			got, out, over := look(t, c, 10*time.Second)
			if last := fmt.Sprint(out.Calls[len(out.Calls)-1]); got != want.shown || last != want.last || over != want.over || out.Err != nil || time.Since(start) != want.at {
				t.Errorf("look %d, after %v: %q, %s, over %v, %v; want %+v", i+1, time.Since(start), got, last, over, out.Err, want)
			}
		}
		got, out, over := look(t, c, time.Hour)
		if got != "" || !over || out.Err == nil || out.Err.Error() != "enough" || time.Since(start) != 95*time.Second ||
			len(out.Calls) != 3 || out.Calls[2] != (codemode.Called{Name: "slow", Late: true, Text: "done 1m"}) {
			t.Errorf("at the end, after %v: %q, %+v, over %v", time.Since(start), got, out, over)
		}
	})
}

// TestCellEndsAsTimeIsUp: the script is over at the very moment nobody
// waits any longer. Either may be first: what was shown is told once, and so
// is the end.
func TestCellEndsAsTimeIsUp(t *testing.T) {
	const src = `text("a"); text(await tools.slow("10s")); text("b")`
	synctest.Test(t, func(t *testing.T) {
		script := codemode.Script{Tools: []codemode.Tool{slow}, Source: src}
		// The end first: whoever wakes for the time finds it.
		c := codemode.Start(t.Context(), script)
		<-c.Over()
		if got, _, over := look(t, c, 0); got != "a\ndone 10s\nb" || !over {
			t.Errorf("over first: %q, over %v", got, over)
		}
		// The time first: the end is there for the next one to look.
		c = codemode.Start(t.Context(), script)
		if got, _, over := look(t, c, 10*time.Second-1); got != "a" || over {
			t.Errorf("time first: %q, over %v", got, over)
		}
		<-c.Over()
		if got, _, over := look(t, c, time.Hour); got != "done 10s\nb" || !over {
			t.Errorf("then: %q, over %v", got, over)
		}
		// Both at once, whichever it is.
		for range 100 {
			c := codemode.Start(t.Context(), script)
			got, _, over := look(t, c, 10*time.Second)
			if !over {
				var rest string
				rest, _, over = look(t, c, time.Hour)
				got = strings.Trim(got+"\n"+rest, "\n")
			}
			if got != "a\ndone 10s\nb" || !over {
				t.Fatalf("both at once: %q, over %v", got, over)
			}
		}
	})
}

// TestCellTakenAsItShows: a script shows a thousand things while another
// goroutine takes them. None is lost, none comes twice.
func TestCellTakenAsItShows(t *testing.T) {
	c := codemode.Start(t.Context(), codemode.Script{Source: "for (let i = 0; i < 1000; i++) text(i)"})
	var got []string
	for over := false; !over; {
		var out codemode.Outcome
		if out, over = c.Take(); len(out.Shown) > 0 {
			got = append(got, shown(out))
		}
	}
	var want []string
	for i := range 1000 {
		want = append(want, fmt.Sprint(i))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("took %d lines, want 1000", strings.Count(strings.Join(got, "\n"), "\n")+1)
	}
}

// TestCellWoken: whoever waits stops when something comes on wake, or their
// ctx ends. The script does not.
func TestCellWoken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: `text(await tools.slow("1h"))`})
		wake := make(chan struct{})
		time.AfterFunc(time.Minute, func() { close(wake) })
		c.Wait(t.Context(), 2*time.Hour, wake)
		if _, over := c.Take(); over || time.Since(start) != time.Minute {
			t.Errorf("woken after %v, over %v", time.Since(start), over)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		c.Wait(ctx, 2*time.Hour, nil)
		if _, over := c.Take(); over || time.Since(start) != 2*time.Minute {
			t.Errorf("ctx ended after %v, over %v", time.Since(start), over)
		}
		if got, _, over := look(t, c, 2*time.Hour); got != "done 1h" || !over || time.Since(start) != time.Hour {
			t.Errorf("%q after %v, over %v", got, time.Since(start), over)
		}
	})
}

// TestCellStopped: stopped, a script ends with the reason it was given,
// waiting or computing, and its calls end too. One that was over keeps its
// own end, and a second reason changes nothing.
func TestCellStopped(t *testing.T) {
	enough := errors.New("enough")
	t.Run("waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow},
				Source: `text("before"); try { await tools.slow("1h") } catch { text("caught") }; text("after")`})
			time.Sleep(time.Minute)
			c.Stop(enough)
			c.Stop(errors.New("again"))
			<-c.Over()
			out, over := c.Take()
			if !over || shown(out) != "before" || !errors.Is(out.Err, enough) || out.Calls[0].Text != "stopped 1h" {
				t.Errorf("over %v, %+v", over, out)
			}
			<-c.Gone()
		})
	})
	t.Run("computing", func(t *testing.T) {
		c := codemode.Start(t.Context(), codemode.Script{Source: `text("before"); while (true) {}`})
		for { // until it computes
			if out, _ := c.Take(); len(out.Shown) > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		c.Stop(enough)
		<-c.Over()
		if out, over := c.Take(); !over || !errors.Is(out.Err, enough) {
			t.Errorf("over %v, %v", over, out.Err)
		}
		<-c.Gone()
	})
	t.Run("over", func(t *testing.T) {
		c := codemode.Start(t.Context(), codemode.Script{Source: `text("all of it")`})
		<-c.Over()
		c.Stop(enough)
		if out, over := c.Take(); !over || shown(out) != "all of it" || out.Err != nil {
			t.Errorf("over %v, %q, %v", over, shown(out), out.Err)
		}
	})
}

// TestCellLeftBehind: a script in a function that nothing stops, here one
// of Go's that the test holds: a second after it was told to stop, it is
// over for whoever waits, and gone once the function returns. What it does
// then is not heard of.
func TestCellLeftBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := make(chan struct{})
		c := codemode.Start(t.Context(), codemode.Script{
			Source: `text("before"); ALL_TOOLS; text("after")`,
			Tools:  []codemode.Tool{{Name: "held", Doc: func() string { <-held; return "" }}},
		})
		time.Sleep(time.Minute) // 5 s to compute, and one to stop
		select {
		case <-c.Gone():
			t.Error("gone already")
		case <-c.Over():
		}
		if out, over := c.Take(); !over || shown(out) != "before" || out.Err == nil || !strings.Contains(out.Err.Error(), "computed for 5s") {
			t.Errorf("over %v, %q, %v", over, shown(out), out.Err)
		}
		close(held)
		<-c.Gone()
		if out, _ := c.Take(); len(out.Shown) > 0 {
			t.Errorf("shown afterwards: %q", shown(out))
		}
	})
}
