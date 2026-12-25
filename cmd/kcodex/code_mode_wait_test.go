package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecWaits: a script hands back, and the model waits for its end; the
// person sees both. One that still runs when the model is done is stopped,
// and the person is told. Lesson 72.
func TestExecWaits(t *testing.T) {
	s := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", `text("first"); yield_control(); await new Promise(done => setTimeout(done, 300)); text("last")`)),
		modeltest.Calls(modeltest.Call("call_2", "wait", `{"cell_id":"1","yield_time_ms":60000}`)), modeltest.Answer("好了。"),
		modeltest.Calls(modeltest.CustomCall("call_3", "exec", `yield_control(); await new Promise(done => setTimeout(done, 3600000))`)), modeltest.Answer("都发出去了。"))
	configHome(t, "model = \"gpt-5.5\"\nopenai_base_url = \""+s.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)

	_, errs := execOut(t, "exec", "-enable", "code_mode", "做")
	for _, want := range []string{"\n script 1 still runs after ", ":\nfirst\n", "\nwaiting for script 1, 1m0s at most\n succeeded in ", ":\nlast\n"} {
		if !strings.Contains(errs, want) {
			t.Errorf("exec does not say %q:\n%s", want, errs)
		}
	}
	if strings.Contains(errs, "still running") {
		t.Errorf("exec says that a script still ran:\n%s", errs)
	}
	_, errs = execOut(t, "exec", "-enable", "code_mode", "发")
	if want := "\nwarning: script 1 was still running, and stopped with the session: what the answer says of it may not be done\n"; !strings.Contains(errs, want) {
		t.Errorf("exec does not say %q:\n%s", want, errs)
	}
}

// TestPrintWaits: how a call of wait reads: how long at most, if it says,
// that it is to stop a script; and how it went. The clock is a fake one: on a
// real one the 0ms is 1ms now and then.
func TestPrintWaits(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		args, output string
		success      *bool
		want         string
	}{
		{`{"cell_id":"3"}`, "Script running with cell ID 3\nWall time 11.0 seconds\nOutput:\nhalf", &yes, "waiting for script 3\n script 3 still runs after 0ms:\nhalf\n"},
		{`{"cell_id":"3","terminate":true}`, "Script terminated\nWall time 0.0 seconds\nOutput:\nCalls it had made", &yes, "stopping script 3\n succeeded in 0ms:\nCalls it had made\n"},
		{`{"cell_id":"4"}`, "error: there is no script 4", &no, "waiting for script 4\n failed in 0ms:\nerror: there is no script 4\n"},
	} {
		synctest.Test(t, func(t *testing.T) {
			var b strings.Builder
			p := &execPrinter{w: &b}
			call := modeltest.Call("c", "wait", tc.args)
			p.print(engine.ToolStarted{Call: call})
			p.print(engine.ToolDone{Call: call, Output: tc.output, Success: tc.success})
			if b.String() != tc.want {
				t.Errorf("%s: prints\n%s\nwant\n%s", tc.args, b.String(), tc.want)
			}
		})
	}
	var b strings.Builder
	p := &execPrinter{w: &b}
	p.leftRunning(nil)
	p.leftRunning([]int{1, 4})
	if want := "warning: scripts 1, 4 were still running, and stopped with the session: what the answer says of it may not be done\n"; b.String() != want {
		t.Errorf("%q, want %q", b.String(), want)
	}
}

// TestExecScriptSays: what a script says while the model is at something
// else is printed once, as the model gets it; control characters in it do
// nothing. Lesson 73.
func TestExecScriptSays(t *testing.T) {
	g := modeltest.NewGate()
	s := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", `store("n", 1); yield_control(); await new Promise(done => setTimeout(done, 50)); notify("found\u001b[2J it")`)),
		modeltest.Answer("在找。").Hold(0, g), modeltest.Answer("找到了。"))
	configHome(t, "model = \"gpt-5.5\"\nopenai_base_url = \""+s.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)
	go func() { // well after the script is over, unless this machine is very slow: then the test fails
		<-g.Reached()
		time.Sleep(2 * time.Second)
		g.Open()
	}()
	out, errs := execOut(t, "exec", "-enable", "code_mode", "找")
	if want := "\nscript 1 says:\nfound"; strings.Count(errs, want) != 1 || strings.Contains(errs, "\x1b[2J") {
		t.Errorf("want %q, once:\n%q", want, errs)
	}
	if want := "\nStored for later scripts: \"n\" (1 B)\n"; !strings.Contains(errs, want) {
		t.Errorf("want %q:\n%s", want, errs)
	}
	if !strings.Contains(out, "找到了。") {
		t.Errorf("the answer: %q", out)
	}
}
