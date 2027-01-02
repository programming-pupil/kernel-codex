package codemode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// Lesson 74: scripts in processes of their own. This test binary is their
// host, started once more; most of what can go wrong between the two is
// tried in pipes, with a goroutine at the other end.

func TestMain(m *testing.M) {
	switch arg := strings.Join(os.Args[1:], " "); arg {
	case "script-host":
		Serve(os.Stdin, os.Stdout)
		return
	case "script-host environ": // one that shows what it was started with
		fmt.Println(`{"type":"ready","protocol":1}`)
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		wd, _ := os.Getwd()
		newSpeaker(os.Stdout).say(message{Type: msgShow, Text: strings.Join(append(os.Environ(), "in "+wd), "\n")}, true)
		fmt.Println(`{"type":"end"}`)
		return
	case "script-host greedy": // one that takes 100 MB, and does not look after itself
		fmt.Println(`{"type":"ready","protocol":1}`)
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		all := make([]byte, 100<<20)
		for i := 0; i < len(all); i += 4 << 10 {
			all[i] = 1
		}
		for {
			fmt.Println(`{"type":"alive"}`)
			time.Sleep(alive)
		}
	case "script-parent": // a program that runs a script nothing stops, and is killed over it
		h := processes()
		open := h.start
		h.start = func() (*process, error) {
			p, err := open()
			if err == nil {
				fmt.Println(p.pid)
			}
			return p, err
		}
		Run(context.Background(), Script{Source: stuckScript, Limits: Limits{Busy: time.Hour}, Host: h})
		return
	}
	if os.Getenv("KCODEX_TEST_SCRIPTS") == "pipes" {
		everyScript = inPipes()
	}
	os.Exit(m.Run())
}

// processes is a real host: this binary.
func processes(args ...string) *Host {
	h := &Host{Path: os.Args[0], Args: append([]string{"script-host"}, args...)}
	return &Host{start: h.open}
}

// unguarded is a real host too, and nobody looks from here at how much memory
// its processes take.
func unguarded() *Host {
	open := processes().start
	return &Host{start: func() (*process, error) {
		p, err := open()
		if err == nil {
			p.pid = 0
		}
		return p, err
	}}
}

// inPipes is a host without a process.
func inPipes() *Host {
	return talkingTo(func(in io.Reader, out io.Writer) { serve(in, out, false) })
}

// talkingTo is a host whose other end is f, in a goroutine.
func talkingTo(f func(in io.Reader, out io.Writer)) *Host {
	return &Host{start: func() (*process, error) {
		theirs, in := io.Pipe()
		out, ours := io.Pipe()
		over := make(chan struct{})
		go func() {
			defer close(over)
			f(theirs, ours)
			_, _ = ours.Close(), theirs.Close()
		}()
		return newProcess(in, out, func() { _, _ = out.Close(), in.Close() }, func() string { <-over; return "it just ended" }), nil
	}}
}

const (
	// stuckScript is in Go code that nothing stops, for hours.
	stuckScript = `text("before"); /^(?=(a+)+$)/.test("a".repeat(60) + "b"); text("after")`
	// deepScript sets a field of an object with sixty thousand proxies around
	// it. The engine goes through them, call in call.
	deepScript = `text("before"); let o = {}; for (let i = 0; i < 6e4; i++) o = new Proxy(o, {}); o.x = 1; text("after")`
)

func shownBy(out Outcome) string {
	var all []string
	for _, p := range out.Shown {
		all = append(all, p.Text+p.ImageURL)
	}
	return strings.Join(all, "\n")
}

// TestTheSameInPipes runs the tests of this package once more, with every
// script at the other end of a pipe: nobody is to notice.
//
// Two are left out. In TestCellLeftBehind a function of this program holds
// the script up: that is not in the script's process, and holds nobody up
// there. In TestStopsAtItsLimits one script ends otherwise: it throws
// something that cannot be shown for a loop in it, and the word for that is
// now the loop.
func TestTheSameInPipes(t *testing.T) {
	if everyScript != nil {
		t.Skip("this is that run")
	}
	// The time limit is its own: if this run is ended, that one still ends.
	cmd := exec.Command(os.Args[0], "-test.timeout=5m", "-test.skip=TestCellLeftBehind|TestStopsAtItsLimits|TestInA")
	cmd.Env = append(cmd.Environ(), "KCODEX_TEST_SCRIPTS=pipes")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// TestInAProcess: a script in a process of its own does all it does here.
func TestInAProcess(t *testing.T) {
	var said []string
	var store Store
	_ = store.put("n", "[1,2]")
	looked := make(chan struct{}) // the late call is answered then: the script says no more until the first Take
	echo := Tool{Name: "echo", Doc: func() string { return "says it again" }, Call: func(ctx context.Context, in string) func() Reply {
		return func() Reply {
			if strings.Contains(in, "late") {
				select {
				case <-looked:
				case <-ctx.Done():
				}
			}
			return Reply{Data: []byte("{\n\"was\": " + in + "}")}
		}
	}}
	c := Start(t.Context(), Script{Host: processes(), Store: &store, Tools: []Tool{echo}, Notify: func(s string) { said = append(said, s) }, Source: `
		text(ALL_TOOLS);
		const all = await Promise.all([1, 2, 3].map(i => tools.echo({i})));
		text(all.map(a => a.was.i));
		text([load("n"), load("none")]);
		store("m", {"<é>": "\u2028"});
		image("data:image/png;base64,AA==");
		const late = tools.echo({late: true});
		yield_control();
		await late; await new Promise(r => setTimeout(r, 1));
		notify("half way");
		(async () => { throw new Error("nobody looks") })();
		null.x`})
	c.Wait(t.Context(), time.Minute, nil) // until yield_control
	first, _ := c.Take()
	close(looked)
	<-c.Gone()
	<-c.Over()
	last, _ := c.Take()
	want := `[{"name":"echo","description":"says it again"}]` + "\n[1,2,3]\n[[1,2],null]\ndata:image/png;base64,AA=="
	if got := shownBy(first); got != want || len(first.Calls) != 4 {
		t.Errorf("showed %s\nwant %s\n%d calls", got, want, len(first.Calls))
	}
	var wrong *ScriptError
	if !errors.As(last.Err, &wrong) || !strings.HasPrefix(wrong.Message, "TypeError") || !slices.Equal(wrong.Lines, []string{"at line 13, column 8"}) {
		t.Errorf("ended with %q", last.Err)
	}
	if v, _ := store.get("m"); !slices.Equal(said, []string{"half way"}) || v != `{"<é>":"\u2028"}` && v != "{\"<é>\":\"\u2028\"}" ||
		!slices.Equal(last.Missed, []string{"none"}) || len(last.Unseen) != 1 {
		t.Errorf("said %q, stored %q, missed %q, unseen %q", said, v, last.Missed, last.Unseen)
	}
}

// TestInAProcessItDies: a script that would be the end of this program is
// the end of its process, and those beside it run on.
func TestInAProcessItDies(t *testing.T) {
	var store Store
	beside := Start(t.Context(), Script{Host: processes(), Store: &store, Source: `
		while (!load("dead")) await new Promise(r => setTimeout(r, 10));
		text("still here, with " + load("kept"))`})
	out := Run(t.Context(), Script{Host: processes(), Store: &store, Source: `store("kept", 7);` + deepScript})
	want := "the process of the script died: stack overflow. No other script is affected, and what was stored is still there"
	if got := shownBy(out); got != "before" || out.Err == nil || out.Err.Error() != want {
		t.Errorf("showed %q, %v", got, out.Err)
	}
	_ = store.put("dead", "true")
	<-beside.Over()
	if out, _ := beside.Take(); shownBy(out) != "still here, with 7" || out.Err != nil {
		t.Errorf("the one beside it showed %q, %v", shownBy(out), out.Err)
	}
}

// TestInAProcessLimits: what stops a script there is its process's end: also
// one that is in Go code.
func TestInAProcessLimits(t *testing.T) {
	big := Tool{Name: "big", Call: func(context.Context, string) func() Reply {
		return func() Reply { return Reply{Text: strings.Repeat("y", 4<<20)} }
	}}
	guarded, itself := processes(), unguarded()
	for name, tc := range map[string]struct {
		host            *Host
		src, shown, err string
	}{
		"a list that grows":    {guarded, `text("before"); const a = []; for (;;) a.push({n: a.length})`, "before", "more than 64 MB of memory"},
		"a string that does":   {guarded, `text("before"); let s = "x"; for (;;) s += s`, "before", "more than 64 MB of memory"},
		"a loop":               {guarded, `text("before"); for (;;);`, "before", "computed for 300ms"},
		"a regular expression": {guarded, stuckScript, "before", "computed for 300ms"},
		// It sees for itself, too: no more than 120 MB, and a moment to look.
		"a list, unguarded": {itself, `text("before"); const page = "x".repeat(1 << 20), a = []; for (let i = 0; i < 120; i++) a.push(page + i);
			for (const end = Date.now() + 300; Date.now() < end;); text(a.length)`, "before", "more than 64 MB of memory"},
		"results it holds on": {itself, `text("before"); const a = []; for (let i = 0; i < 20; i++) a.push(tools.big()); await Promise.all(a); text(a.length)`, "before", "more than 32 MB of memory"},
		// Not too much: 80 MB in use of 128, and 200 more by and by.
		"what it lets go of": {itself, `const page = "x".repeat(1 << 20), keep = Array.from({length: 80}, (_, i) => page + i);
			for (let i = 0; i < 200; i++) page + i; text(keep.length)`, "80", ""},
	} {
		t.Run(name, func(t *testing.T) {
			start, limits := time.Now(), Limits{Memory: 64 << 20, Busy: time.Minute} // megabytes, under -race
			if strings.Contains(tc.err, "computed") {
				limits.Busy = 300 * time.Millisecond
			} else if strings.Contains(tc.err, "32 MB") { // enough of them, and read soon
				limits.Memory /= 2
			} else if tc.err == "" {
				limits.Memory *= 2
			}
			c := Start(t.Context(), Script{Host: tc.host, Source: tc.src, Tools: []Tool{big}, Limits: limits})
			<-c.Over()
			out, _ := c.Take()
			if got := shownBy(out); got != tc.shown || (out.Err == nil) != (tc.err == "") || out.Err != nil && !strings.Contains(out.Err.Error(), tc.err) {
				t.Errorf("showed %q, %v", got, out.Err)
			}
			<-c.Gone()
			if took := time.Since(start); took > 30*time.Second {
				t.Errorf("it was there for %v", took)
			}
		})
	}
}

// TestLetGo: what a script has let go of does not count against it, however
// late Go is in taking it back. Here it does not come to that by itself.
//
// The memory is that of all this process: a script of an earlier test that
// ends just now takes with it what the limit was set by. So it is tried
// again, with another limit, till nothing came between. Lesson 77.
func TestLetGo(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	try := func() string {
		runtime.GC()
		var why error
		w := &watch{alone: true, limits: Limits{Memory: memory() + stacks() + 32<<20}, stop: func(err error) { why = err }}
		var kept [][]byte
		take := func() {
			kept = nil
			for range 64 {
				kept = append(kept, make([]byte, 1<<20))
			}
		}
		take()
		kept = nil
		if w.check(); why != nil {
			return "it holds nothing any more, and was stopped: " + why.Error()
		}
		take()
		if w.check(); why == nil {
			return "it holds twice what it may, and was not stopped"
		}
		runtime.KeepAlive(kept)
		return ""
	}
	wrong := try()
	for range 20 {
		if wrong == "" {
			return
		}
		time.Sleep(100 * time.Millisecond)
		wrong = try()
	}
	t.Error(wrong)
}

// TestInAProcessGuard: a process that takes too much, and does not see it, is
// ended from here.
func TestInAProcessGuard(t *testing.T) {
	if _, ok := procgroup.Resident(os.Getpid()); !ok {
		t.Skip("there is no telling here how much a process takes")
	}
	out := Run(t.Context(), Script{Host: processes("greedy"), Source: "x", Limits: Limits{Memory: 1 << 20}})
	if out.Err == nil || !strings.Contains(out.Err.Error(), "more than 1 MB of memory") {
		t.Error(out.Err)
	}
}

// TestInAProcessStopped: stopped, a script is gone at once, whatever it is
// at. And one is that has not begun.
func TestInAProcessStopped(t *testing.T) {
	enough := errors.New("enough")
	for name, src := range map[string]string{"stuck": stuckScript, "waiting": `text("before"); await new Promise(r => setTimeout(r, 1e9))`} {
		t.Run(name, func(t *testing.T) {
			c := Start(t.Context(), Script{Host: processes(), Source: src, Limits: Limits{Busy: time.Hour}})
			for shown := ""; shown != "before"; time.Sleep(time.Millisecond) {
				out, _ := c.Take()
				shown += shownBy(out)
			}
			start := time.Now()
			c.Stop(enough)
			<-c.Over()
			if out, over := c.Take(); !over || !errors.Is(out.Err, enough) {
				t.Errorf("over %v, %v", over, out.Err)
			}
			<-c.Gone()
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("gone after %v", took)
			}
		})
	}
	t.Run("not begun", func(t *testing.T) {
		for range 20 {
			c := Start(t.Context(), Script{Host: processes(), Source: `store("n", 1)`})
			c.Stop(enough)
			<-c.Over()
			<-c.Gone()
		}
	})
}

// TestInAProcessNobodyIsLeft: kcodex is killed, and can clean up nothing.
// The script's process notices by itself, though its script takes all of a
// processor, and nothing stops it.
func TestInAProcessNobodyIsLeft(t *testing.T) {
	cmd := exec.Command(os.Args[0], "script-parent")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Fscan(out, &pid); err != nil || pid < 2 {
		t.Fatal(pid, err)
	}
	time.Sleep(100 * time.Millisecond) // it is at it by then; if not, no harm
	if !running(pid) {
		t.Error("the script's process is not there")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	// After five seconds it says that it is there, and dies of that: nobody
	// reads it. It is to be gone long before.
	for end := time.Now().Add(3 * time.Second); running(pid); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
			t.Fatal("the script's process is there still")
		}
	}
}

// TestInAProcessEnvironment: what a script's process finds of kcodex's
// environment, and where it is.
func TestInAProcessEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "a key")
	t.Setenv("TZ", "UTC")
	out := Run(t.Context(), Script{Host: processes("environ"), Source: "x"})
	if got := shownBy(out); got != "GOTRACEBACK=none\nTZ=UTC\nin /" {
		t.Errorf("it has %q, %v", got, out.Err)
	}
}

// TestInAProcessCheck: what is no host is told from one that is.
func TestInAProcessCheck(t *testing.T) {
	if err := (&Host{Path: os.Args[0], Args: []string{"script-host"}}).Check(t.Context()); err != nil {
		t.Error(err)
	}
	for path, want := range map[string]string{
		"/bin/echo":            "the process of the script sent a line that is no message",
		"/usr/bin/true":        "it just ended",
		"/usr/bin/false":       "exit status 1",
		t.TempDir() + "/moved": "it cannot be started",
	} {
		if err := (&Host{Path: path, Args: []string{"script-host"}}).Check(t.Context()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
	// A script finds out too, and says that nothing was done.
	out := Run(t.Context(), Script{Host: &Host{Path: "/no/such/program"}, Source: "text(1)"})
	if got := fmt.Sprint(out.Err); got != "the script did not run, not a line of it: no process could be started for it (no such file or directory)" {
		t.Error(got)
	}
}

// TestInAProcessAround: what goes around the host is started, with the host behind it, by the name the system has for
// it; and a script runs in the cage that there is for it as it does without.
func TestInAProcessAround(t *testing.T) {
	t.Setenv("TZ", "UTC")
	link := t.TempDir() + "/host"
	if err := os.Symlink(os.Args[0], link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	real, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{Path: link, Args: []string{"script-host", "environ"}, Around: func(path string) []string {
		if path != real {
			t.Errorf("it is asked about %s, and the system calls it %s", path, real)
		}
		return []string{"/usr/bin/env", "TZ=Asia/Tokyo"}
	}}
	if got := shownBy(Run(t.Context(), Script{Host: h, Source: "x"})); !strings.Contains(got, "\nTZ=Asia/Tokyo\n") {
		t.Errorf("it has %q", got)
	}
	h = &Host{Path: link, Args: []string{"script-host"}, Around: cage.Bare}
	for range 2 {
		out := Run(t.Context(), Script{Host: h, Source: `text([3, 1, 2].sort().join("") + new Date(0).getHours())`})
		if got := shownBy(out); got != "1230" {
			t.Errorf("in the cage: %q, %v", got, out.Err)
		}
	}
}

// TestInAProcessLastMoment: a process closes its files before it is gone.
// What is told is what it died of, not that it was killed then. One that has
// closed them and stays is killed.
func TestInAProcessLastMoment(t *testing.T) {
	for do, want := range map[string]string{
		"exec >&-; i=0; while [ $i -lt 10000 ]; do i=$((i+1)); done; exit 3": "the process of the script died: exit status 3",
		"exec sleep 60 >&-": "the process of the script died: signal: killed",
	} {
		if err := (&Host{Path: "/bin/sh", Args: []string{"-c", do}}).Check(t.Context()); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", do, err, want)
		}
	}
}

// TestNonsense: a process that does not say what it may. It is ended, and so
// is the script: with what it had said before.
func TestNonsense(t *testing.T) {
	const ready = `{"type":"ready","protocol":1}` + "\n"
	const show = `{"type":"show","text":"before"}` + "\n"
	for name, tc := range map[string]struct{ says, err string }{
		"nothing":             {"", "the script did not run, not a line of it: the process of the script died: it just ended"},
		"half a line":         {`{"type":"rea`, "died"},
		"something else":      {"Usage: program FILE\n", "sent a line that is no message: \"Usage: program FILE\\n\""},
		"no ready":            {show, `it is no host for scripts: it began with "show"`},
		"another version":     {`{"type":"ready","protocol":7}` + "\n", "it is of another version (7, not 1)"},
		"no end":              {ready + show, "the process of the script died: it just ended. No other script is affected"},
		"half an end":         {ready + show + `{"type":"end"}`, "the process of the script died"},
		"not JSON":            {ready + show + "fatal error: oops\n", "a line that is no message"},
		"a list":              {ready + show + "[1,2]\n", "a line that is no message"},
		"another type":        {ready + show + `{"type":"rm"}` + "\n", `a message of the type "rm"`},
		"ready again":         {ready + show + ready, `a message of the type "ready"`},
		"a call left out":     {ready + show + `{"type":"call","id":1}` + "\n", "the call 1, after 0 calls"},
		"a call twice":        {ready + show + strings.Repeat(`{"type":"call"}`+"\n", 2), "the call 0, after 1 calls"},
		"a call too many":     {ready + show + `{"type":"call"}` + "\n" + `{"type":"call","id":1}` + "\n" + `{"type":"call","id":2}` + "\n", "the call 2, after 2 calls"},
		"a tool there is not": {ready + show + `{"type":"call","tool":1}` + "\n", "a call of the tool 1, and there are 1"},
		"a tool below none":   {ready + show + `{"type":"call","tool":-1}` + "\n", "a call of the tool -1"},
		"a reply not given":   {ready + show + `{"type":"got","id":3}` + "\n", "it has the reply 3"},
		"a reply below none":  {ready + show + `{"type":"got","id":-1}` + "\n", "it has the reply -1"},
		"a line without end":  {ready + show + strings.Repeat("x", maxLine+1), "a line of more than 49 MB"},
	} {
		t.Run(name, func(t *testing.T) {
			h := talkingTo(func(in io.Reader, out io.Writer) {
				go func() { _, _ = io.Copy(io.Discard, in) }()
				_, _ = io.WriteString(out, tc.says)
			})
			never := Tool{Name: "never", Call: func(ctx context.Context, _ string) func() Reply {
				return func() Reply { return Reply{Text: "ran"} }
			}}
			c := Start(t.Context(), Script{Host: h, Source: "x", Tools: []Tool{never}, Limits: Limits{Calls: 2}})
			<-c.Over()
			out, _ := c.Take()
			want := ""
			if strings.Contains(tc.says, ready+show) {
				want = "before"
			}
			if got := shownBy(out); got != want || out.Err == nil || !strings.Contains(out.Err.Error(), tc.err) {
				t.Errorf("showed %q, %v; want %q", got, out.Err, tc.err)
			}
			<-c.Gone()
		})
	}
}

// TestNobodyHome: a process that lives, and does nothing it is there for, is
// given up; one whose script waits an hour is not.
func TestNobodyHome(t *testing.T) {
	const ready = `{"type":"ready","protocol":1}` + "\n"
	for name, tc := range map[string]struct {
		says string
		read bool
		took time.Duration
	}{
		"not even ready":            {"", true, silence},
		"silent":                    {ready, true, silence},
		"takes nothing":             {ready, false, silence},
		"asks, and takes no answer": {ready + strings.Repeat(`{"type":"put","key":"k","text":"1"}`+"\n", 3), false, silence},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := talkingTo(func(in io.Reader, out io.Writer) {
					gone := make(chan struct{})
					if tc.read {
						go func() { _, _ = io.Copy(io.Discard, in); close(gone) }()
						_, _ = io.WriteString(out, tc.says)
						<-gone
						return
					}
					if _, err := io.WriteString(out, tc.says); err != nil {
						return
					}
					for { // it goes on saying that it is there
						if _, err := io.WriteString(out, `{"type":"alive"}`+"\n"); err != nil {
							return
						}
						time.Sleep(alive)
					}
				})
				start := time.Now()
				out := Run(t.Context(), Script{Host: h, Source: "x"})
				if took := time.Since(start); took != tc.took || out.Err == nil || !strings.Contains(out.Err.Error(), "said nothing for 15s") {
					t.Errorf("after %v: %v", took, out.Err)
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) { // four results at once, and it takes 10 s for each
		h := talkingTo(func(in io.Reader, out io.Writer) {
			from := bufio.NewReader(in)
			_, _ = io.WriteString(out, ready)
			_, _ = from.ReadString('\n')
			for i := range 4 {
				fmt.Fprintf(out, `{"type":"call","id":%d}`+"\n", i)
			}
			for range 4 {
				time.Sleep(10 * time.Second)
				line, _ := from.ReadBytes('\n')
				var m message
				_ = json.Unmarshal(line, &m)
				fmt.Fprintf(out, `{"type":"got","id":%d}`+"\n", m.ID)
			}
			_, _ = io.WriteString(out, `{"type":"end"}`+"\n")
		})
		tool := Tool{Name: "x", Call: func(context.Context, string) func() Reply { return func() Reply { return Reply{Text: "x"} } }}
		start := time.Now()
		out := Run(t.Context(), Script{Host: h, Source: "x", Tools: []Tool{tool}})
		if took := time.Since(start); took != 40*time.Second || out.Err != nil {
			t.Errorf("after %v: %v", took, out.Err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		out := Run(t.Context(), Script{Host: inPipes(), Source: `await new Promise(r => setTimeout(r, 3600e3)); text("there")`})
		if shownBy(out) != "there" || out.Err != nil {
			t.Error(shownBy(out), out.Err)
		}
	})
}

// TestSpeaker: what a script shows goes at once, or, if something went just
// before, soon; what cannot wait takes it along.
func TestSpeaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out strings.Builder
		s := newSpeaker(&out)
		went := func(when, want string) {
			t.Helper()
			s.mu.Lock() // it may be writing
			defer s.mu.Unlock()
			var got []string
			for _, l := range strings.Fields(out.String()) {
				got = append(got, strings.TrimSuffix(strings.TrimPrefix(l, `{"type":"`), `"}`))
			}
			if g := strings.Join(got, " "); g != want {
				t.Errorf("%s: %s, want %s", when, g, want)
			}
		}
		s.say(message{Type: msgShow}, false)
		went("the first", "show")
		s.say(message{Type: msgMore}, false)
		s.say(message{Type: msgPicture}, false)
		went("two more", "show")
		time.Sleep(linger)
		synctest.Wait()
		went("a little later", "show more picture")
		s.say(message{Type: msgShow}, false)
		went("again", "show more picture")
		s.say(message{Type: msgYield}, true)
		went("and what cannot wait", "show more picture show yield")
	})
}

// TestReplyNoJSON: a tool says that its result is JSON, and it is none. The
// script gets the text, on whichever side it is.
func TestReplyNoJSON(t *testing.T) {
	odd := Tool{Name: "odd", Call: func(context.Context, string) func() Reply {
		return func() Reply { return Reply{Data: []byte(`{"n": 1`), Text: "as it is"} }
	}}
	for _, h := range []*Host{nil, inPipes()} {
		out := Run(t.Context(), Script{Host: h, Tools: []Tool{odd}, Source: `text(await tools.odd())`, Limits: Limits{Busy: time.Second}})
		if got := shownBy(out); got != "as it is" || out.Err != nil {
			t.Errorf("host %v: %q, %v", h != nil, got, out.Err)
		}
	}
}

// TestTooLong: what is too long to go over in one piece. Text goes in
// several, and is as it was; the rest is refused, on whichever side it is.
func TestTooLong(t *testing.T) {
	long := Tool{Name: "long", Text: true, Call: func(_ context.Context, in string) func() Reply {
		return func() Reply { return Reply{Text: strings.Repeat("z", maxPayload+1)} }
	}}
	for _, h := range []*Host{nil, inPipes()} {
		out := Run(t.Context(), Script{Host: h, Tools: []Tool{long}, Limits: Limits{Shown: 8 << 20, Busy: time.Minute}, Source: `
			text("<" + "é".repeat(1.5e6) + ">"); text("next");
			for (const f of [() => tools.long("x"), () => tools.long("x".repeat(9e6)), () => notify("y".repeat(2e6)), () => store("k", "x".repeat(5e6)), () => store("k".repeat(201), 1)]) {
				try { await f(); text("no error") } catch (e) { text(e.message) }
			}
			text(load("k".repeat(3e6)) === undefined)`})
		want := "<" + strings.Repeat("é", 1.5e6) + ">\nnext\nlong: the result is 8 MB, more than 8 MB: ask for less of it\nlong: the input is 8.6 MB, more than 8 MB\n" +
			"notify() is for a line or two: text() shows what is long\nstore(\"k\"): the value is 4.8 MB as JSON, more than 4 MB: store only the fields you need\n" +
			"store(\"" + strings.Repeat("k", 201) + "\"): the key is 201 bytes long, more than 200\ntrue"
		if got := shownBy(out); got != want || out.Err != nil {
			t.Errorf("host %v: %d bytes, want %d; it ends %q, %v", h != nil, len(got), len(want), got[max(len(got)-900, 0):], out.Err)
		}
		if len(out.Missed) != 1 || len(out.Missed[0]) > maxKey+3 {
			t.Errorf("missed %d keys", len(out.Missed))
		}
	}
}

// TestHeldUpCall: a call waits for its turn, and the script goes on, and is
// heard; the calls start in the order it made them.
func TestHeldUpCall(t *testing.T) {
	var mu sync.Mutex
	var order []string
	turn := make(chan struct{})
	add := Tool{Name: "add", Text: true, Call: func(_ context.Context, in string) func() Reply {
		<-turn
		mu.Lock()
		order = append(order, in)
		mu.Unlock()
		return func() Reply { return Reply{Text: in} }
	}}
	c := Start(t.Context(), Script{Host: inPipes(), Tools: []Tool{add}, Source: `
		const all = []; for (let i = 0; i < 9; i++) all.push(tools.add(String(i)));
		text("asked"); yield_control(); text(await Promise.all(all)); tools.add("last")`})
	c.Wait(t.Context(), time.Minute, nil)
	if out, over := c.Take(); shownBy(out) != "asked" || over || len(out.Calls) != 9 {
		t.Errorf("showed %q, over %v, %d calls", shownBy(out), over, len(out.Calls))
	}
	close(turn)
	<-c.Over()
	if got := strings.Join(order, " "); got != "0 1 2 3 4 5 6 7 8 last" {
		t.Errorf("started %s", got)
	}
}
