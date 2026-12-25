package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 72: a script that takes long hands back what it has, and runs on.

// workshop is a session as far as its scripts go: turns that share them,
// and one floor. Its tools: work({min}) takes so many minutes, add_note
// keeps a note.
type workshop struct {
	t     *testing.T
	cells *tools.Cells
	floor *engine.Floor
	came  chan struct{} // closed when something comes in for the turn; nil: nothing does
	notes []string
	reg   *tools.Registry
	start time.Time
	last  time.Duration // how long the last call took
}

func newWorkshop(t *testing.T, cells *tools.Cells) *workshop {
	w := &workshop{t: t, cells: cells, floor: engine.NewFloor(), start: time.Now()}
	w.reg = tools.MustRegistry(tools.CodeMode(), tools.CodeModeWait(),
		tools.Parallel(tools.New(codexapi.Tool{Type: "function", Name: "work", Parameters: json.RawMessage(`{}`)},
			func(ctx context.Context, a struct{ Min float64 }) (string, error) {
				select {
				case <-time.After(time.Duration(a.Min * float64(time.Minute))):
					return "done", nil
				case <-ctx.Done(): // it gives up, but not at once: the answer is the engine's
					time.Sleep(time.Millisecond)
					return "", errors.New("given up")
				}
			})),
		tools.New(codexapi.Tool{Type: "function", Name: "add_note", Parameters: json.RawMessage(`{}`)},
			func(_ context.Context, a struct{ Text string }) (string, error) {
				w.notes = append(w.notes, a.Text)
				return "noted", nil
			}))
	t.Cleanup(func() {
		cells.Close()
		time.Sleep(time.Second) // for work to give up
	})
	return w
}

// call runs a turn of one call, and returns what the model reads of it.
func (w *workshop) call(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
	w.t.Helper()
	replies := []modeltest.Reply{modeltest.Calls(call)}
	if _, stopped := ctx.Deadline(); !stopped {
		replies = append(replies, modeltest.Answer("好了。"))
	}
	turn := tools.Turn{Truncation: models.TruncationPolicy{Mode: models.Tokens, Limit: 10000}, Scriptable: w.reg.Specs(), Nested: engine.Nested, Cells: w.cells, Outlive: engine.Outlive}
	if w.came != nil {
		turn.Came = func() <-chan struct{} { return w.came }
	}
	cfg, got, success := engine.Config{Model: modeltest.New(w.t, replies...), ModelName: "fake", Floor: w.floor}, codexapi.Result{}, false
	cfg.Tools, cfg.RunOutput, cfg.Parallel = w.reg.Specs(), w.reg.RunOutput, w.reg.Parallel
	cfg.FinishesOnCancel, cfg.MakesCalls = w.reg.FinishesOnCancel, w.reg.MakesCalls
	start := time.Now()
	cfg.Notify = func(ev engine.Event) {
		if d, ok := ev.(engine.ToolDone); ok && d.Parent == "" {
			got, success, w.last = codexapi.Result{Text: d.Output, Parts: d.Parts}, *d.Success, time.Since(start)
		}
	}
	if _, err := engine.RunTurn(tools.WithTurn(ctx, turn), cfg, &history.History{}, "做"); err != nil && ctx.Err() == nil {
		w.t.Fatal(err)
	}
	return got, success
}

// exec runs a script, and wait asks after one; both check what the model
// reads, that it is a success unless it starts with "error" or a script
// that failed, and that it took so long.
func (w *workshop) exec(script string, took time.Duration, want string) {
	w.t.Helper()
	w.is(w.t.Context(), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: script}, took, want)
}

func (w *workshop) wait(args string, took time.Duration, want string) {
	w.t.Helper()
	w.is(w.t.Context(), modeltest.Call("w", "wait", args), took, want)
}

func (w *workshop) is(ctx context.Context, call codexapi.Item, took time.Duration, want string) {
	w.t.Helper()
	got, ok := w.call(ctx, call)
	if good := !regexp.MustCompile("^(error|Script failed|Script aborted)").MatchString(want); ok != good {
		w.t.Errorf("%s: success is %v", call.CallInput(), ok)
	}
	if w.last != took {
		w.t.Errorf("%s: took %v, want %v", call.CallInput(), w.last, took)
	}
	reads(w.t, got, want)
}

const runs1 = "Script running with cell ID 1\nWall time T\nOutput:\n"

// long is a script of three minutes that shows something each minute.
const long = `
	for (const n of [1, 2, 3]) {
		text(await tools.work({min: 1}) + " " + n);
		await tools.add_note({text: "note " + n});
	}`

// TestWait: a script runs on when its time is up; wait gives what is new,
// and how it ended, once.
func TestWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		w.exec(long, 11*time.Second, runs1+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		w.wait(`{"cell_id":"1","yield_time_ms":60000}`, 61*time.Second,
			runs1+"done 1\nCalls it has made so far: work ×2, add_note\nOf those, not over yet: work")
		w.wait(`{"cell_id":"1","yield_time_ms":300000}`, 108*time.Second, completed+"done 2\ndone 3")
		w.wait(`{"cell_id":"1"}`, 0, "error: script 1 is over, and you have been told all of it")
		w.wait(`{"cell_id":"2"}`, 0, "error: there is no script 2")
		w.wait(`{"cell_id":"call_3"}`, 0, `error: cell_id is a number, as in "Script running with cell ID 3"; not "call_3"`)
		if got := strings.Join(w.notes, ", "); got != "note 1, note 2, note 3" {
			t.Errorf("notes: %s", got)
		}
	})
}

// TestWaitTimes: how long a call waits: what it asks for, within bounds.
func TestWaitTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		for _, tc := range []struct {
			asks string
			took time.Duration
		}{
			{"", 11 * time.Second},
			{`// @exec: {"yield_time_ms": 0}` + "\n", 250 * time.Millisecond},
			{`// @exec: {"yield_time_ms": 9999}` + "\n", 9999 * time.Millisecond},
			{`// @exec: {"yield_time_ms": 120000}` + "\n", 121 * time.Second},
			{`// @exec: {"yield_time_ms": 3600000}` + "\n", 301 * time.Second},
		} {
			out, _ := w.call(t.Context(), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: tc.asks + "await tools.work({min: 100})"})
			if !strings.HasPrefix(out.Text, "Script running") || w.last != tc.took {
				t.Errorf("%s: took %v, want %v: %s", tc.asks, w.last, tc.took, out.Text)
			}
		}
		for ms, took := range map[string]time.Duration{"0": 5 * time.Second, "5000": 5 * time.Second, "10000": 11 * time.Second, "900000": 301 * time.Second} {
			w.call(t.Context(), modeltest.Call("w", "wait", `{"cell_id":"1","yield_time_ms":`+ms+`}`))
			if w.last != took {
				t.Errorf("wait for %s took %v, want %v", ms, w.last, took)
			}
		}
		w.exec("// @exec: {\"yield_time\": 5}\ntext(1)", 0, "error: exec pragma only supports `yield_time_ms` and `max_output_tokens`; got `yield_time`")
		w.exec("// @exec: {\"max_output_tokens\": 0}\n// two\nlet x = ;", 0, failed+"Script error:\nSyntaxError: Unexpected token ;\n    at line 3, column 9")
	})
}

// TestWaitTokens: how much of what was shown the model reads: what it asks
// for, and no more than its policy has.
func TestWaitTokens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		show := `text("a".repeat(4000)); await tools.work({min: 1}); text("b".repeat(4000)); await tools.work({min: 1}); text("c".repeat(80000));`
		out, _ := w.call(t.Context(), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: "// @exec: {\"max_output_tokens\": 100}\n" + show})
		if n := strings.Count(out.Text, "a"); n < 380 || n > 420 || !strings.Contains(out.Text, "900 tokens truncated") {
			t.Errorf("%d a's, want 400, in %s", n, out.Text)
		}
		out, _ = w.call(t.Context(), modeltest.Call("w", "wait", `{"cell_id":"1","yield_time_ms":60000,"max_tokens":50}`))
		if n := strings.Count(out.Text, "b"); n < 180 || n > 220 {
			t.Errorf("%d b's, want 200", n)
		}
		out, _ = w.call(t.Context(), modeltest.Call("w", "wait", `{"cell_id":"1","yield_time_ms":60000,"max_tokens":1000000}`))
		if n := strings.Count(out.Text, "c"); n < 39900 || n > 40100 {
			t.Errorf("%d c's, want 40000: the policy's 10,000 tokens", n)
		}
		// More than is kept of it, whatever is read: said, for the script ran
		// on and showed all that for nothing.
		out, _ = w.call(t.Context(), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: `for (let i = 0; i < 30; i++) text("d".repeat(100000))`})
		if want := "\n(1951453 bytes in the middle of what was shown are left out, too many to keep: show less.)"; !strings.HasSuffix(out.Text, want) {
			t.Errorf("ends in %q, want %q", out.Text[len(out.Text)-150:], want)
		}
	})
}

// TestYieldControlled: a script says itself that there is something to look
// at, and runs on.
func TestYieldControlled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		w.exec(`text("first"); const w = tools.work({min: 1}); yield_control(); await w; text("second")`, 0, runs1+"first\nCalls it has made so far: work\nOf those, not over yet: work")
		w.wait(`{"cell_id":"1","yield_time_ms":70000}`, time.Minute, completed+"second")
	})
}

// TestWaitTerminate: the model stops a script. What it has done stays done,
// and it is told what that is; a script that was over by then says how it
// went, as if nobody had stopped it.
func TestWaitTerminate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		w.exec("// @exec: {\"yield_time_ms\": 90000}\n"+long, 91*time.Second, runs1+"done 1\nCalls it has made so far: work ×2, add_note\nOf those, not over yet: work")
		w.wait(`{"cell_id":"1","terminate":true}`, 0, "Script terminated\nWall time T\nOutput:\n"+
			"Calls it had made, which are not undone: work ×2 (1 failed), add_note\nCalls still running then:\n- work failed: stopped after 31.0s: the script was stopped")
		w.wait(`{"cell_id":"1"}`, 0, "error: script 1 is over, and you have been told all of it")
		if got := strings.Join(w.notes, ", "); got != "note 1" {
			t.Errorf("notes: %s", got)
		}
		w.exec(long, 11*time.Second, strings.Replace(runs1, "1", "2", 1)+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		time.Sleep(time.Hour) // between turns: the call that runs ends, and no other starts
		if len(w.notes) != 1 {
			t.Errorf("notes: %q", w.notes)
		}
		w.wait(`{"cell_id":"2","yield_time_ms":300000}`, 2*time.Minute, completed+"done 1\ndone 2\ndone 3")
		w.exec(`setTimeout(() => text("late"), 20000); text("early"); await new Promise(done => setTimeout(done, 30000))`, 11*time.Second, strings.Replace(runs1, "1", "3", 1)+"early")
		time.Sleep(time.Hour)
		w.wait(`{"cell_id":"3","terminate":true}`, 0, completed+"late")
	})
}

// TestWaitTerminateMany: calls that ended the same are one line, not one
// each. Whether the tool gives up first, with no more to say than that it was
// to, or the engine is first to say why, reads the same.
func TestWaitTerminateMany(t *testing.T) {
	for range 20 { // it is luck which of the two is first
		synctest.Test(t, func(t *testing.T) {
			w := newWorkshop(t, tools.NewCells(0))
			w.reg = tools.MustRegistry(tools.CodeMode(), tools.CodeModeWait(),
				tools.Parallel(tools.New(codexapi.Tool{Type: "function", Name: "count", Parameters: json.RawMessage(`{}`)},
					func(ctx context.Context, a struct{ Shelf int }) (string, error) {
						select {
						case <-time.After(6 * time.Second):
							return fmt.Sprint(a.Shelf), nil
						case <-ctx.Done():
							return "", ctx.Err()
						}
					})))
			w.exec("await Promise.all(Array.from({length: 40}, (_, i) => tools.count({shelf: i})))", 11*time.Second,
				runs1+"(Nothing new is shown.)\nCalls it has made so far: count ×40\nOf those, not over yet: count ×32")
			w.wait(`{"cell_id":"1","terminate":true}`, 0, "Script terminated\nWall time T\nOutput:\nCalls it had made, which are not undone: count ×40 (32 failed)\n"+
				"Calls still running then:\n- count ×8 failed: stopped after 5.0s: the script was stopped\n- count ×24 failed: aborted before dispatch")
		})
	}
}

// TestWaitSteered: the user says something while a script runs: the call
// that waits for it is over, the script is not. Said before the call, it
// waits for a quarter of a second: a short script is over by then.
func TestWaitSteered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		w.came = make(chan struct{})
		time.AfterFunc(3*time.Second, func() { close(w.came) })
		w.exec(long, 3*time.Second, runs1+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		w.wait(`{"cell_id":"1"}`, 250*time.Millisecond, runs1+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		w.exec(`text(await tools.work({min: 0.001}))`, 60*time.Millisecond, completed+"done")
		w.came = nil
		w.wait(`{"cell_id":"1","yield_time_ms":300000}`, 3*time.Minute-3250*time.Millisecond-60*time.Millisecond, completed+"done 1\ndone 2\ndone 3")
	})
}

// TestWaitAtTheEnd: the script is over just before its time is up, or the
// user says something, or just after. Either way the model is told of the
// end once, and of all that was shown, once. That the two are settled under
// one lock is for the tests of codemode.Cell.
func TestWaitAtTheEnd(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  int  // when the script is over, in ms; its time is up at 9000
		said bool // the user says something then, not its time is up
		args string
		want string // what the call that started it shows, and the one after
	}{
		{"over, then its time", 8999, false, "", "123456789 "},
		{"its time, then over", 9001, false, "", "12345678 9"},
		{"at once", 9000, false, "", "123456789"}, // either way
		{"over, then a word", 8999, true, "", "123456789 "},
		{"a word, then over", 9001, true, "", "12345678 9"},
		{"at once with a word", 9000, true, "", "123456789"},
		{"its time, over, then stopped", 9001, false, `,"terminate":true`, "12345678 9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorkshop(t, tools.NewCells(0))
				yield := 9000
				if tc.said {
					yield, w.came = 60000, make(chan struct{})
					time.AfterFunc(9*time.Second, func() { close(w.came) })
				}
				out, _ := w.call(t.Context(), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: fmt.Sprintf(`// @exec: {"yield_time_ms": %d}
					const end = new Promise(done => setTimeout(done, %d));
					for (let i = 1; i <= 8; i++) { await new Promise(done => setTimeout(done, 1000)); text(i) }
					await end; text(9);`, yield, tc.end)})
				got := lines(out.Text) + " "
				if strings.HasPrefix(out.Text, "Script running") {
					if tc.args != "" {
						time.Sleep(time.Second)
					}
					out, _ = w.call(t.Context(), modeltest.Call("w", "wait", `{"cell_id":"1"`+tc.args+`}`))
					got += lines(out.Text)
				}
				if tc.end == 9000 {
					got = strings.ReplaceAll(got, " ", "")
				}
				if got != tc.want || !strings.HasPrefix(out.Text, "Script completed") {
					t.Errorf("shown %q, want %q, and at last %s", got, tc.want, out.Text)
				}
				w.wait(`{"cell_id":"1"}`, 0, "error: script 1 is over, and you have been told all of it")
			})
		})
	}
}

// lines are the lines of an answer that are one digit.
func lines(s string) string {
	return strings.Join(regexp.MustCompile(`(?m)^\d$`).FindAllString(s, -1), "")
}

// TestWaitStopped: the turn is stopped while exec, or wait, waits for the
// script: it is stopped too, and the answer says how far it got.
func TestWaitStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		stop := func(after time.Duration) context.Context {
			ctx, cancel := context.WithTimeout(t.Context(), after)
			t.Cleanup(cancel)
			return ctx
		}
		const aborted = "Script aborted by user\nWall time T\nOutput:\n"
		w.is(stop(5*time.Second), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: long}, 5*time.Second,
			aborted+"Calls it had made, which are not undone: work (1 failed)\nCalls still running then:\n- work failed: aborted by user after 5.0s")
		w.exec(long, 11*time.Second, strings.Replace(runs1, "1", "2", 1)+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		w.is(stop(55*time.Second), modeltest.Call("w", "wait", `{"cell_id":"2","yield_time_ms":100000}`), 55*time.Second,
			aborted+"done 1\nCalls it had made, which are not undone: work ×2 (1 failed), add_note\nCalls still running then:\n- work failed: aborted by user after 6.0s")
		if n := w.cells.Running(); len(n) > 0 {
			t.Errorf("running: %v", n)
		}
	})
}

// TestCells: the scripts of a session are stopped, as the user stops a turn
// that is not theirs, and how far they got is there to ask; then the
// session is closed.
func TestCells(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(4))
		w.wait(`{"cell_id":"3"}`, 0, "error: script 3 is not to be had here: it was started before this session was resumed, or forked. What it did is done; look at what is there before you run it again")
		w.exec(`text("a"); const w = tools.work({min: 5}); yield_control(); await w`, 0, strings.Replace(runs1, "1", "5", 1)+"a\nCalls it has made so far: work\nOf those, not over yet: work")
		w.exec(`text("b"); const w = tools.work({min: 5}); yield_control(); await w`, 0, strings.Replace(runs1, "1", "6", 1)+"b\nCalls it has made so far: work\nOf those, not over yet: work")
		w.wait(`{"cell_id":"6","yield_time_ms":300000}`, 5*time.Minute, "Script completed\nWall time T\nOutput:\n(The script showed nothing: text(value) shows you a value.)")
		w.exec(`const w = tools.work({min: 5}); yield_control(); await w`, 0, strings.Replace(runs1, "1", "7", 1)+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		synctest.Wait() // the work of 5 was done at the same moment as that of 6
		if ids := w.cells.Running(); !slices.Equal(ids, []int{7}) {
			t.Errorf("running: %v", ids)
		}
		if ids := w.cells.Stop(t.Context()); !slices.Equal(ids, []int{7}) || len(w.cells.Running()) > 0 {
			t.Errorf("stopped %v, running %v", ids, w.cells.Running())
		}
		w.wait(`{"cell_id":"7"}`, 0, "Script aborted by user\nWall time T\nOutput:\nCalls it had made, which are not undone: work (1 failed)\nCalls still running then:\n- work failed: aborted by user after 0.1s")
		w.exec(`const w = tools.work({min: 5}); yield_control(); await w`, 0, strings.Replace(runs1, "1", "8", 1)+"(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work")
		w.cells.Close()
		if ids := w.cells.Running(); len(ids) > 0 {
			t.Errorf("running: %v", ids)
		}
		w.exec(`text(1)`, 0, "error: the session is closed: no new scripts")
	})
}

// TestCellsFull: eight run at a time, and of those that are over, the last
// eight are kept for somebody to ask.
func TestCellsFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		start := func(minutes int) string {
			out, _ := w.call(t.Context(), codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec",
				Input: fmt.Sprintf(`yield_control(); await new Promise(done => setTimeout(done, %d)); text("end")`, minutes*60000)})
			return strings.SplitN(out.Text, "\n", 2)[0]
		}
		for i := range 8 {
			if got, want := start(1+i), fmt.Sprintf("Script running with cell ID %d", i+1); got != want {
				t.Errorf("%s, want %s", got, want)
			}
		}
		const full = "error: 8 scripts are running, and no more can (cells 1, 2, 3, 4, 5, 6, 7, 8): wait for one, or stop one with wait and terminate, then run this one again"
		w.exec(`text(1)`, 0, full)
		time.Sleep(time.Hour)
		for range 4 {
			start(1)
			time.Sleep(time.Hour)
		}
		start(100) // 13
		w.wait(`{"cell_id":"4"}`, 0, "error: script 4 is over, but how it went is not known any more: more than 8 scripts ended without anybody asking")
		for _, id := range []string{"5", "12"} {
			w.wait(`{"cell_id":"`+id+`"}`, 0, completed+"end")
		}
	})
}

// TestNoWait: a model that has no wait gets the script's end, however long
// that takes.
func TestNoWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		turn := tools.Turn{Cells: tools.NewCells(0), Outlive: engine.Outlive}
		out, _ := scripted(t, t.Context(), turn, `await new Promise(done => setTimeout(done, 3600000)); text("end")`, orders())
		reads(t, out, completed+"end")
		if took := time.Since(start); took != time.Hour {
			t.Errorf("took %v", took)
		}
	})
}

// TestWaitDescribed: exec's description tells of what takes long if there
// is wait; and where there is nothing to call, or no scripts are wanted,
// wait goes with exec.
func TestWaitDescribed(t *testing.T) {
	about := func(ts []codexapi.Tool) (names string, yields bool) {
		for _, s := range ts {
			names += s.Name + " "
			yields = yields || strings.Contains(s.Description, "yield_control()") && strings.Contains(s.Description, "yield_time_ms")
		}
		return names, yields
	}
	specs := func(more ...tools.Tool) []codexapi.Tool {
		return tools.MustRegistry(append(more, tools.CodeMode(), tools.RequestUserInput())...).Specs()
	}
	none := func(string) bool { return false }
	for _, tc := range []struct {
		name   string
		ts     []codexapi.Tool
		want   string
		yields bool
	}{
		{"with wait", tools.ForScripts(specs(tools.CodeModeWait(), orders()[1]), nil), "add_note exec request_user_input wait ", true},
		{"without", tools.ForScripts(specs(orders()[1]), nil), "add_note exec request_user_input ", false},
		{"scripts only", tools.OnlyScripts(specs(tools.CodeModeWait(), orders()[1]), nil, none), "exec request_user_input wait ", true},
		{"scripts only, without", tools.OnlyScripts(specs(orders()[1]), nil, none), "exec request_user_input ", false},
		{"nothing to call", tools.ForScripts(specs(tools.CodeModeWait()), nil), "request_user_input ", false},
		{"nothing to call, scripts only", tools.OnlyScripts(specs(tools.CodeModeWait()), nil, none), "request_user_input ", false},
		{"no scripts", tools.WithoutScripts(specs(tools.CodeModeWait(), orders()[1])), "add_note request_user_input ", false},
	} {
		names, yields := about(tc.ts)
		ns := strings.Fields(names)
		slices.Sort(ns)
		if got := strings.Join(ns, " ") + " "; got != tc.want || yields != tc.yields {
			t.Errorf("%s: %s, tells of what takes long: %v; want %s, %v", tc.name, got, yields, tc.want, tc.yields)
		}
	}
	// A script does not find it.
	out, _ := scripted(t, t.Context(), tools.Turn{Truncation: models.TruncationPolicy{}}, `text(ALL_TOOLS.map(t => t.name)); text(typeof tools.wait)`, []tools.Tool{orders()[1], tools.CodeModeWait()})
	reads(t, out, completed+"[\"add_note\"]\nundefined")
}

// TestLastCell: the IDs a history tells of.
func TestLastCell(t *testing.T) {
	call := func(id string) codexapi.Item {
		return codexapi.Item{Type: "custom_tool_call", CallID: id, Name: "exec", Input: "1"}
	}
	items := []codexapi.Item{
		codexapi.UserMessage("Script running with cell ID 99"),
		call("a"), codexapi.ToolResult(call("a"), codexapi.Result{Text: runs1}),
		call("b"), codexapi.ToolResult(call("b"), codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("Script running with cell ID 12\nWall time"), {Type: "input_image", ImageURL: "x"}}}),
		call("c"), codexapi.ToolResult(call("c"), codexapi.Result{Text: "Script running with cell ID 7\n"}),
		call("d"), codexapi.ToolResult(call("d"), codexapi.Result{Text: completed + "Script running with cell ID 50"}),
	}
	if got := tools.LastCell(items); got != 12 {
		t.Errorf("%d, want 12", got)
	}
	items = append(items, codexapi.ScriptNotice(call("a"), 13, "script 14")) // Lesson 73
	if got := tools.LastCell(items); got != 13 {
		t.Errorf("%d, want 13: a script said something", got)
	}
	if got := tools.LastCell(nil); got != 0 {
		t.Errorf("%d for none", got)
	}
}
