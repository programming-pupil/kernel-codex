//go:build darwin || linux

package main

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// typist is a person at a terminal on which kcodex runs: a real process, a
// real pseudoterminal (Lesson 51).
type typist struct {
	t    *testing.T
	m    *unifiedexec.Manager
	id   int
	seen string // all the terminal has shown
	exit int    // kcodex's exit status, once id is 0
	dir  string // where it runs
}

// atRealTerminal runs a shell line on a terminal; $K in it is kcodex exec
// with the flags every test gives it, talking to api; $A is the same without
// -yolo, which asks before a command runs (Lesson 110). A line that starts
// with one of them is kcodex alone: it takes the shell's place, so that exit is its
// own status. A shell that waited for it would get the Ctrl+C too, and
// dash, the sh of Ubuntu, then exits with 130, whatever kcodex exits with.
func atRealTerminal(t *testing.T, api *apitest.Server, line string) *typist {
	t.Helper()
	cmd := kcodex(t, &fakeAPI{URL: strings.TrimSuffix(api.URL(), "/v1")})
	p := &typist{t: t, m: unifiedexec.NewManager(), dir: cmd.Dir}
	t.Cleanup(p.m.Close)
	k := "'" + cmd.Path + "' exec -color never"
	if strings.HasPrefix(line, "$") {
		line = "exec " + line
	}
	line = strings.NewReplacer("$K", k+" -yolo", "$A", k).Replace(line)
	out, err := p.m.Run(t.Context(), unifiedexec.Command{Line: line, Dir: cmd.Dir, TTY: true,
		Env: shellenv.Env{Base: cmd.Env}}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	p.took(out)
	return p
}

func (p *typist) took(out unifiedexec.Output) {
	p.id, p.exit = out.SessionID, out.ExitCode
	_, text, _ := strings.Cut(out.Text(10_000, models.TruncationPolicy{Mode: "bytes", Limit: 1 << 20}), "Output:\n")
	p.seen += strings.ReplaceAll(text, "\r\n", "\n")
}

// types types s, and waits a moment for what comes of it.
func (p *typist) types(s string) {
	p.t.Helper()
	if p.id == 0 {
		p.t.Fatalf("kcodex exited with %d before %q was typed:\n%s", p.exit, s, p.seen)
	}
	out, err := p.m.Write(p.t.Context(), p.id, s, 250*time.Millisecond)
	if err != nil {
		p.t.Fatalf("typing %q: %v", s, err)
	}
	p.took(out)
}

// look types Ctrl+U, which empties the line being typed, and so does
// nothing between lines: to type nothing at all is to wait 5 seconds, as
// write_stdin has it.
const look = "\x15"

// sees waits for the terminal to show s, or for kcodex to exit if s is "".
func (p *typist) sees(s string) {
	p.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); p.types(look) {
		if s != "" && strings.Contains(p.seen, s) || s == "" && p.id == 0 {
			return
		}
		if p.id == 0 {
			break
		}
	}
	p.t.Fatalf("the terminal does not show %q; exit %d, session %d:\n%s", s, p.exit, p.id, p.seen)
}

// lastRead is the last result of a call api's model read.
func lastRead(api *apitest.Server) string {
	ps := api.Prompts()
	input := ps[len(ps)-1].Input
	for i := len(input) - 1; i >= 0; i-- {
		if input[i].IsToolOutput() {
			return input[i].Output
		}
	}
	return ""
}

// TestExecAskTypedAhead: the user pressed 1 and Enter while the model was
// at work. That is no answer to a question that was not there yet: the
// question waits for one.
func TestExecAskTypedAhead(t *testing.T) {
	g := modeltest.NewGate()
	api := apitest.New(t, modeltest.Calls(askCall("call_1", whichNotes)).Hold(0, g), modeltest.Answer("删了 1。"))
	p := atRealTerminal(t, api, "$K 把过期的笔记删掉")
	g.Wait(t)
	p.types("1\n")
	g.Open()
	p.sees("> ")
	if strings.Contains(p.seen, "→") {
		t.Fatalf("answered with what was typed before:\n%s", p.seen)
	}
	if !regexp.MustCompile(`skips it \((2m0s|1m59s|1m5\ds) left\)`).MatchString(p.seen) {
		t.Errorf("the question does not say how long there is:\n%s", p.seen)
	}
	p.types("2\n")
	p.sees("")
	if out := lastRead(api); p.exit != 0 || out != `{"answers":{"which":{"answers":["只删 1"]}}}` {
		t.Errorf("exit %d, the model reads %s\n%s", p.exit, out, p.seen)
	}
}

// TestExecAskPasted: both answers come in one go, while the first question
// is open. The second is not thrown away as typed ahead: it is the answer
// to the other question of the same call.
func TestExecAskPasted(t *testing.T) {
	api := apitest.New(t, modeltest.Calls(askCall("call_1", whichNotes, howLong)), modeltest.Answer("好。"))
	p := atRealTerminal(t, api, "$K 把过期的笔记删掉")
	p.sees("> ")
	p.types("2\n1\n")
	p.sees("")
	if out := lastRead(api); out != `{"answers":{"keep":{"answers":["30 天"]},"which":{"answers":["只删 1"]}}}` {
		t.Errorf("the model reads %s\n%s", out, p.seen)
	}
}

// TestExecAskTimeout: nobody types. kcodex goes on by itself; what is
// typed too late answers nothing, not even the question that comes next.
func TestExecAskTimeout(t *testing.T) {
	g := modeltest.NewGate()
	api := apitest.New(t, modeltest.Calls(askCall("call_1", whichNotes)), modeltest.Calls(askCall("call_2", howLong)).Hold(0, g), modeltest.Answer("好。"))
	p := atRealTerminal(t, api, "$K -ask-wait 2s 把过期的笔记删掉")
	p.sees("no answer in time: the model goes on without one")
	g.Wait(t)
	if out := lastRead(api); !strings.HasPrefix(out, "The user did not answer within 2s;") {
		t.Errorf("the model reads %s", out)
	}
	p.types("1\n") // to the question that is gone
	g.Open()
	p.sees("以后留几天？")
	p.types("2\n")
	p.sees("")
	if out := lastRead(api); out != `{"answers":{"keep":{"answers":["90 天"]}}}` {
		t.Errorf("the model reads %s\n%s", out, p.seen)
	}
}

// TestExecAskStops: Ctrl+C at the question stops the turn, as anywhere
// else; Ctrl+D closes the question, and the turn goes on.
func TestExecAskStops(t *testing.T) {
	api := apitest.New(t, modeltest.Calls(askCall("call_1", whichNotes)))
	p := atRealTerminal(t, api, "$K 把过期的笔记删掉")
	p.sees("> ")
	p.types("\x03")
	p.sees("")
	if !strings.Contains(p.seen, "turn interrupted\n") || p.exit != 1 {
		t.Errorf("Ctrl+C: exit %d\n%s", p.exit, p.seen)
	}

	api = apitest.New(t, modeltest.Calls(askCall("call_1", whichNotes)), modeltest.Answer("没删，等你定。"))
	p = atRealTerminal(t, api, "$K 把过期的笔记删掉")
	p.sees("> ")
	p.types("\x04")
	p.sees("")
	if out := lastRead(api); !strings.HasPrefix(out, "The question was closed without an answer.") || p.exit != 0 {
		t.Errorf("Ctrl+D: exit %d, the model reads %s\n%s", p.exit, out, p.seen)
	}
}

// TestExecAskBackground: kcodex was started with &. It does not wait for an
// answer that cannot be typed, nor is it stopped for reading the terminal.
func TestExecAskBackground(t *testing.T) {
	api := apitest.New(t, modeltest.Calls(askCall("call_1", whichNotes)), modeltest.Answer("没删，等你定。"))
	p := atRealTerminal(t, api, "set -m; $K 把过期的笔记删掉 & wait $!; echo status $?")
	p.sees("status 0")
	if out := lastRead(api); !strings.HasPrefix(out, "The question was closed without an answer.") {
		t.Errorf("the model reads %s", out)
	}
	if !strings.Contains(strings.Join(strings.Fields(p.seen), " "), "kcodex runs in the background of this terminal, and nobody can type an answer") {
		t.Errorf("kcodex does not say why:\n%s", p.seen)
	}
}
