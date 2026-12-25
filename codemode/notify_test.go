package codemode_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// Lesson 73: notify.

// told collects what goes out by itself, with the second.
type told struct {
	start time.Time
	mu    sync.Mutex
	said  []string
}

func (o *told) notify(text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.said = append(o.said, fmt.Sprintf("%.0f %s", time.Since(o.start).Seconds(), text))
}

func (o *told) all() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.said)
}

// TestNotify: whoever waits for the script gets what it says with the rest,
// at once; while nobody does, it goes out by itself. Each is told once.
func TestNotify(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := &told{start: time.Now()}
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Notify: o.notify, Source: `
			for (let i = 1; i <= 6; i++) {
				await tools.slow("10s");
				text("text " + i);
				notify({found: i});
			}`})
		at := func(want string, wantSecond float64, waits time.Duration) {
			t.Helper()
			got, _, over := look(t, c, waits)
			if s := time.Since(o.start).Seconds(); got != want || s != wantSecond || over {
				t.Errorf("%q at %v s, over %v; want %q at %v s", got, s, over, want, wantSecond)
			}
		}
		at("text 1\n{\"found\":1}", 10.02, time.Minute) // it waits a minute, and has it at 10 s
		time.Sleep(25 * time.Second)                    // nobody waits: 20 and 30 go out
		at("text 2\ntext 3\ntext 4\n{\"found\":4}", 40.02, time.Minute)
		at("", 45.02, 5*time.Second)
		synctest.Wait()
		if want := []string{`20 {"found":2}`, `30 {"found":3}`}; !slices.Equal(o.all(), want) {
			t.Errorf("went out: %q, want %q", o.all(), want)
		}
		time.Sleep(time.Minute)
		if got, _, over := look(t, c, 0); got != "text 5\ntext 6" || !over {
			t.Errorf("at the end %q, over %v", got, over)
		}
		if want := []string{`20 {"found":2}`, `30 {"found":3}`, `50 {"found":5}`, `60 {"found":6}`}; !slices.Equal(o.all(), want) {
			t.Errorf("went out: %q, want %q", o.all(), want)
		}
	})
}

// TestNotifyLastWord: a script whose last line is a notify is over when
// whoever waits hears of it; one that goes on, or takes long to end, is not
// waited for. yield_control() hands back without a look at what is next.
func TestNotifyLastWord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for src, want := range map[string]string{
			`await tools.slow("10s"); notify("done")`:                            "true 10s",
			`await tools.slow("10s"); notify("a"); notify("done")`:               "true 10s",
			`await tools.slow("10s"); notify("a"); await tools.slow("10ms")`:     "true 10.01s",
			`await tools.slow("10s"); notify("a"); await tools.slow("1s")`:       "false 10.02s",
			`await tools.slow("10s"); yield_control(); await tools.slow("10ms")`: "false 10s",
			`tools.slow("1m"); await tools.slow("10s"); notify("done")`:          "false 10.02s", // a call is not over
		} {
			start := time.Now()
			c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: src, Notify: func(string) { t.Errorf("%s: it goes out", src) }})
			_, _, over := look(t, c, time.Minute)
			if got := fmt.Sprint(over, " ", time.Since(start)); got != want {
				t.Errorf("%s: over %s, want %s", src, got, want)
			}
			<-c.Over()
		}
	})
}

// TestNotifyAsTheyStopWaiting: the script says something at the very moment
// nobody waits any longer. Whichever is first, it is told once.
func TestNotifyAsTheyStopWaiting(t *testing.T) {
	const src = `await tools.slow("10s"); notify("now"); await tools.slow("10s")`
	for _, tc := range []struct {
		name           string
		waits          time.Duration // before Take
		shown, wentOut string
	}{
		{"Take first", 0, "", "now"},
		{"notify first", 10 * time.Second, "now", ""}, // the time is up, and Take comes after
	} {
		synctest.Test(t, func(t *testing.T) {
			o := &told{start: time.Now()}
			c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Notify: o.notify, Source: src})
			c.Wait(t.Context(), time.Second, nil) // the time is up at 1 s
			time.Sleep(tc.waits)                  // and whoever waited is slow
			out, _ := c.Take()
			time.Sleep(12 * time.Second)
			synctest.Wait()
			if got := strings.TrimPrefix(strings.Join(o.all(), ","), "10 "); got != tc.wentOut || shown(out) != tc.shown {
				t.Errorf("%s: went out %q, shown %q; want %q, %q", tc.name, got, shown(out), tc.wentOut, tc.shown)
			}
			<-c.Over()
		})
	}
	// Before whoever started it gets to wait: it is theirs.
	synctest.Test(t, func(t *testing.T) {
		o := &told{start: time.Now()}
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Notify: o.notify, Source: `notify("at once"); await tools.slow("10s")`})
		synctest.Wait()
		if got, _, over := look(t, c, time.Minute); got != "at once" || over || o.all() != nil {
			t.Errorf("shown %q, over %v, went out %q", got, over, o.all())
		}
		<-c.Over()
	})
	// On real time, over and over. Somebody looks once: what comes after that
	// goes out, and is not left for a second look that nobody takes.
	halfway := 0
	for i := range 2000 {
		o := &told{start: time.Now()}
		begins := make(chan struct{})
		begin := codemode.Tool{Name: "begin", Call: func(context.Context, string) func() codemode.Reply {
			close(begins)
			return func() codemode.Reply { return codemode.Reply{} }
		}}
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{begin}, Notify: o.notify,
			Source: `tools.begin(); for (let i = 0; i < 20; i++) notify(i)`})
		<-begins
		for at := time.Now(); time.Since(at) < time.Duration(i%100)*time.Microsecond/2; {
		}
		first, over := c.Take()
		<-c.Over()
		if left, _ := c.Take(); !over && shown(left) != "" {
			t.Fatalf("looked at when %q was said; %q went out, and %q was left", shown(first), o.all(), shown(left))
		}
		if !over && shown(first) != "" && o.all() != nil {
			halfway++
		}
	}
	t.Logf("looked at in the middle %d times of 2000", halfway)
	// And whoever looks again and again has all there is, once.
	for range 300 {
		o := &told{start: time.Now()}
		c := codemode.Start(t.Context(), codemode.Script{Notify: o.notify, Source: `
			for (let i = 0; i < 10; i++) { notify("n" + i); await new Promise(f => setTimeout(f)); }`})
		var all []string
		for over := false; !over; {
			var got string
			if got, _, over = look(t, c, 0); got != "" {
				all = append(all, strings.Split(got, "\n")...)
			}
		}
		<-c.Gone()
		for _, s := range o.all() {
			_, s, _ = strings.Cut(s, " ")
			all = append(all, s)
		}
		slices.Sort(all)
		if got := strings.Join(all, " "); got != "n0 n1 n2 n3 n4 n5 n6 n7 n8 n9" {
			t.Fatalf("told %q", got)
		}
	}
}

// TestNotifyBounds: twenty go out, the rest is shown; so is all of one that
// is long, whose start goes out. An empty one is an error. With nobody to
// tell, all is shown.
func TestNotifyBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := &told{start: time.Now()}
		c := codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Notify: o.notify, Source: `
			await tools.slow("10s");
			for (let i = 0; i < 25; i++) notify(i);
			await tools.slow("10s")`})
		look(t, c, time.Second)
		time.Sleep(15 * time.Second)
		if got := o.all(); len(got) != 20 || got[19] != "10 19" {
			t.Errorf("%d went out: %q", len(got), got)
		}
		if got, out, _ := look(t, c, 0); got != "20\n21\n22\n23\n24" || out.Quiet != 5 {
			t.Errorf("shown %q, Quiet %d", got, out.Quiet)
		}
		if _, out, _ := look(t, c, time.Minute); out.Quiet != 0 {
			t.Errorf("Quiet again: %d", out.Quiet)
		}

		o = &told{start: time.Now()}
		c = codemode.Start(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Notify: o.notify, Source: `
			await tools.slow("10s"); notify("a" + "名".repeat(1000))`})
		look(t, c, time.Second)
		<-c.Over()
		if want := "10 a" + strings.Repeat("名", 666) + "… (cut: wait gives you all of it)"; !slices.Equal(o.all(), []string{want}) {
			t.Errorf("went out %q", o.all())
		}
		if got, _, _ := look(t, c, 0); got != "a"+strings.Repeat("名", 1000) {
			t.Errorf("shown %q", got)
		}
	})
	for src, want := range map[string]string{
		`notify(" \n")`:                    `TypeError: notify() takes something to say`,
		`notify((async () => 1)())`:        `TypeError: this is a promise, not its value yet: await it first`,
		`notify("a"); text("b"); exit()`:   ``,
		`notify("a"); await 1; text("b");`: ``,
	} {
		out := codemode.Run(t.Context(), codemode.Script{Source: src})
		if got := first(out.Err); got != want || want == "" && shown(out) != "a\nb" {
			t.Errorf("%s: %q, %q", src, got, shown(out))
		}
	}
}
