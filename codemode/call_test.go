package codemode_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// shop is the tools of the tests here: an order's amounts, and a note. It
// keeps what was called, in the order it was.
type shop struct{ calls []string }

func (s *shop) tools() []codemode.Tool {
	now := func(name string, reply func(input string) codemode.Reply) codemode.Tool {
		return codemode.Tool{Name: name, Call: func(_ context.Context, input string) func() codemode.Reply {
			s.calls = append(s.calls, name+" "+input)
			return func() codemode.Reply { return reply(input) }
		}}
	}
	order := now("get_order", func(input string) codemode.Reply {
		var a struct{ ID int }
		if json.Unmarshal([]byte(input), &a) != nil || a.ID < 1 {
			return codemode.Reply{Text: "no such order: " + input, Failed: true}
		}
		paid := a.ID * 10
		if a.ID%7 == 0 {
			paid--
		}
		return codemode.Reply{Data: fmt.Appendf(nil, `{"id":%d,"total":%d,"paid":%d}`, a.ID, a.ID*10, paid)}
	})
	note := now("add_note", func(input string) codemode.Reply { return codemode.Reply{Text: "noted: " + input} })
	note.Text = true
	return []codemode.Tool{order, note}
}

// slow is a tool that takes as many milliseconds as it is told, and gives
// "done N"; "stopped N" if ctx ends first.
var slow = codemode.Tool{Name: "slow", Text: true, Call: func(ctx context.Context, input string) func() codemode.Reply {
	return func() codemode.Reply {
		d, err := time.ParseDuration(input)
		if err != nil {
			return codemode.Reply{Text: err.Error(), Failed: true}
		}
		select {
		case <-time.After(d):
			return codemode.Reply{Text: "done " + input}
		case <-ctx.Done():
			return codemode.Reply{Text: "stopped " + input, Failed: true}
		}
	}
}}

// TestScriptCallsTools: the script of the lesson, twenty orders and the
// ones whose amounts do not agree; only those are shown.
func TestScriptCallsTools(t *testing.T) {
	s := &shop{}
	out := codemode.Run(t.Context(), codemode.Script{Tools: s.tools(), Source: `
const ids = Array.from({length: 20}, (_, i) => i + 1);
const orders = await Promise.all(ids.map(id => tools.get_order({id})));
const wrong = orders.filter(o => o.total !== o.paid);
text(wrong);
text(await tools.add_note(wrong.length + " wrong"));`})
	want := `[{"id":7,"total":70,"paid":69},{"id":14,"total":140,"paid":139}]` + "\nnoted: 2 wrong"
	if got := shown(out); got != want || out.Err != nil {
		t.Errorf("showed\n%s, %v; want\n%s", got, out.Err, want)
	}
	if len(s.calls) != 21 || s.calls[0] != `get_order {"id":1}` || s.calls[19] != `get_order {"id":20}` || s.calls[20] != "add_note 2 wrong" {
		t.Errorf("called %q", s.calls)
	}
	if len(out.Calls) != 21 || out.Calls[20] != (codemode.Called{Name: "add_note"}) || out.Unseen != nil {
		t.Errorf("calls %+v, unseen %q", out.Calls, out.Unseen)
	}
}

// TestCallsRunSideBySide: calls made together take the time of the
// longest, ones awaited in turn that of all; the time waited is no
// computing.
func TestCallsRunSideBySide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for src, want := range map[string]time.Duration{
			"text(await Promise.all(['3h', '1h', '2h'].map(tools.slow)))":                    3 * time.Hour,
			"text([await tools.slow('3h'), await tools.slow('1h'), await tools.slow('2h')])": 6 * time.Hour,
		} {
			start := time.Now()
			out := codemode.Run(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: src})
			if got := shown(out); got != `["done 3h","done 1h","done 2h"]` || out.Err != nil {
				t.Errorf("%s\nshowed %s, %v", src, got, out.Err)
			}
			if took := time.Since(start); took != want {
				t.Errorf("%s\ntook %v, want %v", src, took, want)
			}
		}
	})
}

// TestFailedCall: a call that failed is an Error where the script awaits
// it: to catch, or the end of the script, with the line it was made at.
func TestFailedCall(t *testing.T) {
	s := &shop{}
	run := func(src string) codemode.Outcome {
		return codemode.Run(t.Context(), codemode.Script{Tools: s.tools(), Source: src})
	}
	out := run(`try { await tools.get_order({id: 0}) } catch (e) { text([e instanceof Error, e.message]) }; text("on")`)
	if got := shown(out); got != `[true,"get_order: no such order: {\"id\":0}"]`+"\non" || out.Err != nil ||
		out.Calls[0] != (codemode.Called{Name: "get_order", Failed: true, Text: `no such order: {"id":0}`}) {
		t.Errorf("showed %s, %v, %+v", got, out.Err, out.Calls)
	}
	out = run("text('kept')\nconst id = 0\nconst o = await tools.get_order({id})\ntext(o)")
	want := "Error: get_order: no such order: {\"id\":0}\n    at line 3, column 32"
	if got := shown(out); got != "kept" || out.Err == nil || out.Err.Error() != want {
		t.Errorf("showed %s, %v; want the error\n%s", got, out.Err, want)
	}
}

// TestWrongInput: what is no input for the tool never gets to it.
func TestWrongInput(t *testing.T) {
	for src, want := range map[string]string{
		"await tools.get_order(7)":                        "TypeError: tools.get_order takes an object: {name: value, ...}",
		"await tools.get_order('7')":                      "TypeError: tools.get_order takes an object: {name: value, ...}",
		"await tools.get_order(null)":                     "TypeError: tools.get_order takes an object: {name: value, ...}",
		"await tools.add_note({text: 'x'})":               "TypeError: tools.add_note takes a string",
		"const o = {}; o.o = o; await tools.get_order(o)": "TypeError: ",
		"await tools.nothing({})":                         "TypeError: Object has no member 'nothing'",
		"tools.get_order = 1":                             "TypeError: ",
		"tools.mine = 1":                                  "TypeError: ",
	} {
		s := &shop{}
		out := codemode.Run(t.Context(), codemode.Script{Tools: s.tools(), Source: src})
		if out.Err == nil || !strings.HasPrefix(out.Err.Error(), want) || len(s.calls) != 0 {
			t.Errorf("%s\ngave %v, called %q; want %s", src, out.Err, s.calls, want)
		}
	}
	// No input is an empty object.
	s := &shop{}
	codemode.Run(t.Context(), codemode.Script{Tools: s.tools(), Source: "await tools.get_order()"})
	if !slices.Equal(s.calls, []string{"get_order {}"}) {
		t.Errorf("called %q", s.calls)
	}
}

// TestCallNotAwaited: it runs to its end all the same, and the outcome
// says what it said; whatever ended the script.
func TestCallNotAwaited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		late := codemode.Called{Name: "slow", Late: true, Text: "done 1h"}
		for _, src := range []string{
			"tools.slow('1h')",
			"tools.slow('1h'); exit()",
			"tools.slow('1h'); nothing()",
			"tools.slow('1h'); tools.slow('1h').then(text); throw 1",
			"await Promise.all([tools.slow('1h'), tools.slow('x')])",
			"text(await Promise.race([tools.slow('1h'), tools.slow('1m')]))",
		} {
			start := time.Now()
			out := codemode.Run(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: src})
			if out.Calls[0] != late || time.Since(start) != time.Hour {
				t.Errorf("%s\n%+v after %v, want %+v after an hour", src, out.Calls, time.Since(start), late)
			}
		}
	})
}

// TestUnseen: an error the script did not look at is not lost.
func TestUnseen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for src, want := range map[string][]string{
			"tools.slow('x'); await tools.slow('1s')":                                                  {`Error: slow: time: invalid duration "x"` + "\n    at line 1, column 11"},
			"const f = async () => { await tools.slow('1s'); nothing() }; f(); await tools.slow('2s')": {"ReferenceError: nothing is not defined\n    at line 1, column 56"},
			// Looked at later is looked at.
			"const p = tools.slow('x'); await tools.slow('1s'); try { await p } catch {}": nil,
			"await Promise.allSettled([tools.slow('x'), tools.slow('y')])":                nil,
		} {
			out := codemode.Run(t.Context(), codemode.Script{Tools: []codemode.Tool{slow}, Source: src})
			if !slices.Equal(out.Unseen, want) || out.Err != nil {
				t.Errorf("%s\nunseen %q, %v; want %q", src, out.Unseen, out.Err, want)
			}
		}
	})
}

// TestPanic: something panics below the script. That ends the script, not
// the program.
func TestPanic(t *testing.T) {
	bad := codemode.Tool{Name: "bad", Call: func(context.Context, string) func() codemode.Reply { panic("oops") }}
	out := codemode.Run(t.Context(), codemode.Script{Tools: []codemode.Tool{bad}, Source: `text("before"); try { await tools.bad() } catch { text("caught") }`})
	if shown(out) != "before" || out.Err == nil || out.Err.Error() != "the script engine panicked: oops" {
		t.Errorf("showed %q, %v", shown(out), out.Err)
	}
}

// TestStoppedAtTheSameTime: a call fails because the turn is stopped, and
// the script would have the failure at once. It is not to hear of it.
func TestStoppedAtTheSameTime(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	last := codemode.Tool{Name: "last", Call: func(context.Context, string) func() codemode.Reply {
		cancel()
		return func() codemode.Reply { return codemode.Reply{Text: "stopped", Failed: true} }
	}}
	out := codemode.Run(ctx, codemode.Script{Tools: []codemode.Tool{last}, Source: `try { await tools.last() } catch { text("caught") }`})
	if len(out.Shown) > 0 || !errors.Is(out.Err, context.Canceled) {
		t.Errorf("showed %q, %v", shown(out), out.Err)
	}
}

// TestTurnStopsCalls: ctx ends while calls run. They stop, and the outcome
// has what they said; what was shown is kept. The script does not hear of
// it: one that catches errors would go on, and seem to have come to its end.
func TestTurnStopsCalls(t *testing.T) {
	for _, src := range []string{
		`text(await tools.slow("1s")); await Promise.all([tools.slow("1h"), tools.slow("2h")]); text("never")`,
		`text(await tools.slow("1s")); for (const d of ["1h", "2h"]) try { await tools.slow(d) } catch { text("caught") }`,
		`text(await tools.slow("1s")); await Promise.allSettled(["1h", "2h"].map(tools.slow)); text("never")`,
	} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			out := codemode.Run(ctx, codemode.Script{Tools: []codemode.Tool{slow}, Source: src})
			if got := shown(out); got != "done 1s" || !errors.Is(out.Err, context.DeadlineExceeded) {
				t.Errorf("%s\nshowed %q, %v", src, got, out.Err)
			}
			if out.Calls[0] != (codemode.Called{Name: "slow"}) || out.Calls[1] != (codemode.Called{Name: "slow", Failed: true, Late: true, Text: "stopped 1h"}) {
				t.Errorf("%s\ncalls %+v", src, out.Calls)
			}
		})
	}
}

// TestCallsLimit: a script calls so many times, and no more.
func TestCallsLimit(t *testing.T) {
	s := &shop{}
	out := codemode.Run(t.Context(), codemode.Script{Tools: s.tools(), Source: "while (true) await tools.add_note('again')", Limits: codemode.Limits{Calls: 3}})
	if len(s.calls) != 3 || len(out.Calls) != 3 || out.Err == nil || !strings.Contains(out.Err.Error(), "a script makes 3 calls at most") {
		t.Errorf("%d calls, %+v, %v", len(s.calls), out.Calls, out.Err)
	}
}

// TestToolHoldsUpTheScript: a tool that is slow to take a call, not to
// answer it, uses up none of the script's time.
func TestToolHoldsUpTheScript(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := codemode.Tool{Name: "busy", Call: func(context.Context, string) func() codemode.Reply {
			time.Sleep(time.Minute)
			return func() codemode.Reply { return codemode.Reply{Text: "ok"} }
		}}
		out := codemode.Run(t.Context(), codemode.Script{Tools: []codemode.Tool{busy}, Source: "text(await tools.busy())"})
		if got := shown(out); got != "ok" || out.Err != nil {
			t.Errorf("showed %q, %v", got, out.Err)
		}
	})
}

// TestReplyIsNeverNowhere: a reply is there from the moment on that its call
// is not waited for any more. A moment in between, and a script that looks
// just then finds nothing to wait for, and is told that it waits for a
// promise nobody will settle. Eight at a time, so that some do look then.
func TestReplyIsNeverNowhere(t *testing.T) {
	now := codemode.Tool{Name: "now", Call: func(context.Context, string) func() codemode.Reply {
		return func() codemode.Reply { return codemode.Reply{Text: "now"} }
	}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				if out := codemode.Run(t.Context(), codemode.Script{Source: `for (let i = 0; i < 400; i++) await tools.now()`, Tools: []codemode.Tool{now}}); out.Err != nil {
					t.Error(out.Err)
					return
				}
			}
		})
	}
	wg.Wait()
}
