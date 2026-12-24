package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestMain: with TILL_SERVE set, this test's program is the till, for a
// test that wants another process.
func TestMain(m *testing.M) {
	if os.Getenv("TILL_SERVE") != "" {
		if os.Getenv("OPENAI_API_KEY") != "" { // it was not to have it
			os.Exit(1)
		}
		limit, _ := strconv.ParseFloat(os.Getenv("TILL_LIMIT"), 64)
		if err := serve(os.Stdin, os.Stdout, 0, limit); err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func toTill(callID, name, arguments string) codexapi.Item {
	c := modeltest.Call(callID, name, arguments)
	c.Namespace = "till"
	return c
}

const refund35 = `{"order_id":"O-88213","amount":35,"reason":"碎了一只"}`

func plain(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(ctx)
}

func wantIn(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}

// TestRun runs the program on a fake model, with the till a process of its
// own: this one, or the command in TILL_COMMAND, "python3 till.py" say.
func TestRun(t *testing.T) {
	t.Setenv("TILL_SERVE", "1")
	t.Setenv("OPENAI_API_KEY", "not for the till")
	till := []string{os.Args[0]}
	if c := os.Getenv("TILL_COMMAND"); c != "" {
		till = strings.Fields(c)
	}
	m := modeltest.New(t,
		modeltest.Calls(toTill("call_1", "get_order", `{"order_id":"O-88213"}`)),
		modeltest.Calls(toTill("call_2", "refund", refund35), toTill("call_3", "refund", `{"order_id":"O-88213","amount":99,"reason":"再退"}`)),
		modeltest.Calls(toTill("call_4", "list_refunds", `{"order_id":"O-88213"}`), toTill("call_5", "get_order", `{"order_id":"O-1"}`)),
		modeltest.Answer("已退 35 元。"))
	var out bytes.Buffer
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, &out, options{till: till, turns: []string{"退 35 元"}, stoppable: plain}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	wantIn(t, out.String(), "\n> 退 35 元\n", "till.get_order {", "陶瓷杯", "till.refund "+refund35, "R-7001", "  → error: ", "no order O-1", "\n已退 35 元。\n")
	if n := strings.Count(out.String(), "R-7001"); n != 2 { // the refund, and the list: the 99 were refused
		t.Errorf("R-7001 is there %d times in\n%s", n, out.String())
	}
}

// pipes is a till in this process, slow with its receipts, and the host at
// the other end.
func pipes(t *testing.T, p *printer, slow time.Duration, limit float64) (h *host, hangUp func()) {
	t.Helper()
	callsR, callsW := io.Pipe()
	resultsR, resultsW := io.Pipe()
	go func() {
		_ = serve(callsR, resultsW, slow, limit)
		_ = resultsW.Close()
	}()
	h, err := dial(resultsR, callsW, p.late)
	if err != nil {
		t.Fatal(err)
	}
	return h, func() { _ = callsW.Close(); _ = callsR.Close(); _ = resultsW.Close() }
}

// TestStopped: the user stops the turn while the receipt prints. The
// refund is paid; the program goes on at once; and the model, told that it
// may have been, looks, and finds it.
func TestStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(toTill("call_1", "refund", refund35)),
			modeltest.Calls(toTill("call_2", "list_refunds", `{"order_id":"O-88213"}`)), modeltest.Answer("已经退过了，不用再退。"))
		var out bytes.Buffer
		p := &printer{w: &out}
		h, hangUp := pipes(t, p, 5*time.Second, 0)
		defer hangUp()
		began, stopped := time.Now(), time.Duration(0)
		err := talk(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, p, h, options{turns: []string{"退 35 元", "你接着办"},
			stoppable: func(ctx context.Context) (context.Context, context.CancelFunc) {
				if stopped = time.Since(began); stopped > 0 {
					return context.WithCancel(ctx)
				}
				return context.WithTimeout(ctx, time.Second)
			}})
		if err != nil {
			t.Fatal(err)
		}
		if stopped != time.Second {
			t.Errorf("the next turn began after %v, want 1s: the till is not waited for", stopped)
		}
		wantIn(t, out.String(), "  stopped\n\n> 你接着办\n", `(late, from the till, call_1: {"refund_id":"R-7001"`, `→ [{"refund_id":"R-7001","amount":35`)
	})
}

// TestTillGone: the till ends while it is at a call, and before another.
func TestTillGone(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(toTill("call_1", "refund", refund35)),
		modeltest.Calls(toTill("call_2", "list_refunds", `{"order_id":"O-88213"}`)), modeltest.Answer("收银台坏了。"))
	var out bytes.Buffer
	callsR, callsW := io.Pipe()
	resultsR, resultsW := io.Pipe()
	go func() {
		_, _ = io.WriteString(resultsW, `{"tools":[{"type":"namespace","name":"till","tools":[{"type":"function","name":"refund","inputSchema":{"type":"object"}},{"type":"function","name":"list_refunds","inputSchema":{"type":"object"}}]}]}`)
		_, _ = callsR.Read(make([]byte, 1024))
		_ = resultsW.Close()
	}()
	p := &printer{w: &out}
	h, err := dial(resultsR, callsW, p.late)
	if err != nil {
		t.Fatal(err)
	}
	if err := talk(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, p, h, options{turns: []string{"退 35 元"}, stoppable: plain}); err != nil {
		t.Fatal(err)
	}
	wantIn(t, out.String(), "error: the till is gone: whether till.refund was done, nobody knows", "error: the till is gone: till.list_refunds was not called")
}

// TestResume: the session goes on in another run of the program, with the
// tools it was started with.
func TestResume(t *testing.T) {
	dir := t.TempDir()
	var id string
	for i, o := range []options{{turns: []string{"在吗"}}, {turns: []string{"退 35 元"}}} {
		script := []modeltest.Reply{modeltest.Answer("在。")}
		if i == 1 {
			script = []modeltest.Reply{modeltest.Calls(toTill("call_1", "refund", refund35)), modeltest.Answer("退了。")}
		}
		var out bytes.Buffer
		p := &printer{w: &out}
		h, hangUp := pipes(t, p, 0, 0)
		o.resume, o.stoppable = id, plain
		if err := talk(t.Context(), kcodex.Config{Model: modeltest.New(t, script...), ModelName: "gpt-6-luna", SessionsDir: dir}, p, h, o); err != nil {
			t.Fatal(err)
		}
		hangUp()
		got := regexp.MustCompile(`session (\S+)`).FindStringSubmatch(out.String())
		if got == nil || id != "" && got[1] != id {
			t.Fatalf("session %s, then\n%s", id, out.String())
		}
		if id = got[1]; i == 1 {
			wantIn(t, out.String(), "R-7001")
		}
	}
}

// refund20 is 20 more, for the other cup.
const refund20 = `{"order_id":"O-88213","amount":20,"reason":"另一只有划痕"}`

// TestLimit: the refund that takes the till to its limit is paid, and the
// till says that it has other tools now: the next request of the same turn
// has them. The model that goes by the history, and calls refund once more,
// reads that it has it no longer; the till hears nothing of that. It is
// another process, as in TestRun: TILL_COMMAND gets the limit after it.
func TestLimit(t *testing.T) {
	t.Setenv("TILL_SERVE", "1")
	t.Setenv("TILL_LIMIT", "30")
	till := []string{os.Args[0]}
	if c := os.Getenv("TILL_COMMAND"); c != "" {
		till = append(strings.Fields(c), "0", "30")
	}
	m := modeltest.New(t, modeltest.Calls(toTill("call_1", "refund", refund35)), modeltest.Calls(toTill("call_2", "refund", refund20)),
		modeltest.Calls(toTill("call_3", "request_refund", refund20)), modeltest.Answer("35 元退了，20 元等店长批。"))
	var out bytes.Buffer
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, &out, options{till: till, turns: []string{"退 35 元，再退 20 元"}, stoppable: plain}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	wantIn(t, out.String(), "  (the till has now: get_order, list_refunds, request_refund)\n  → ", "R-7001",
		"  → error: till.refund is no longer one of your tools, and was not run.", "waiting for the manager")
}

// TestServeLimit: a call that was on its way to the till as the till said
// that it has other tools is the till's to refuse.
func TestServeLimit(t *testing.T) {
	calls := `{"id":"1","name":"refund","arguments":` + refund35 + `}{"id":"2","name":"refund","arguments":` + refund20 + `}{"id":"3","name":"request_refund","arguments":` + refund20 + `}`
	var out bytes.Buffer
	if err := serve(strings.NewReader(calls), &out, 0, 30); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		switch {
		case strings.Contains(l, `"name":"refund"`):
			l = "has refund"
		case strings.Contains(l, `"name":"request_refund"`):
			l = "has request_refund"
		}
		got = append(got, l)
	}
	want := []string{"has refund", "has request_refund",
		`{"id":"1","text":"{\"refund_id\":\"R-7001\",\"amount\":35,\"reason\":\"碎了一只\"}"}`,
		`{"id":"2","text":"no tool refund now","failed":true}`,
		`{"id":"3","text":"{\"amount\":20,\"request_id\":\"Q-1\",\"status\":\"waiting for the manager\"}"}`}
	if !slices.Equal(got, want) {
		t.Errorf("the till says\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestResumeAnotherTill: the session had what the till had last, no refund.
// The till of the next run is a new one, and can refund: what it says as it
// starts is what the session has.
func TestResumeAnotherTill(t *testing.T) {
	dir := t.TempDir()
	var id string
	for i, script := range [][]modeltest.Reply{
		{modeltest.Calls(toTill("call_1", "refund", refund35)), modeltest.Answer("退了。")},
		{modeltest.Calls(toTill("call_2", "refund", refund20)), modeltest.Answer("也退了。")},
	} {
		m := modeltest.New(t, script...)
		var out bytes.Buffer
		p := &printer{w: &out}
		h, hangUp := pipes(t, p, 0, 30)
		if err := talk(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: dir}, p, h,
			options{turns: []string{"退款"}, resume: id, stoppable: plain}); err != nil {
			t.Fatal(err)
		}
		hangUp()
		id = regexp.MustCompile(`session (\S+)`).FindStringSubmatch(out.String())[1]
		var names []string
		for _, fn := range m.Prompts()[0].Tools[0].Tools {
			names = append(names, fn.Name)
		}
		if got := strings.Join(names, " "); got != "get_order list_refunds refund" {
			t.Errorf("run %d starts with %q", i+1, got)
		}
		wantIn(t, out.String(), "R-7001")
	}
}

// quick is a till that does f as a call comes, before the pipe has taken
// all of it.
type quick func()

func (f quick) Write(b []byte) (int, error) { f(); return len(b), nil }

// TestSameMoment: the result is there, and ctx has ended, as run comes to
// look. The result is not lost, whichever run sees first.
func TestSameMoment(t *testing.T) {
	for range 200 {
		ctx, cancel := context.WithCancel(t.Context())
		from, till := io.Pipe()
		go func() { _, _ = io.WriteString(till, `{"tools":[]}`) }()
		var h *host
		h, err := dial(from, quick(func() {
			_, _ = io.WriteString(till, `{"id":"call_1","text":"R-7001"}`)
			for waits := 1; waits > 0; runtime.Gosched() {
				h.mu.Lock()
				waits = len(h.waiting)
				h.mu.Unlock()
			}
			cancel()
		}), func(string, string) { t.Error("late: nobody waited") })
		if err != nil {
			t.Fatal(err)
		}
		if r, err := h.run(ctx, kcodex.DynamicToolCall{CallID: "call_1"}); err != nil || r.Text != "R-7001" {
			t.Fatalf("%+v, %v; want R-7001", r, err)
		}
		_ = till.Close()
	}
}
