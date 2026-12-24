//go:build unix

package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// execTurn returns a registry of the two tools, and a context whose turn
// runs in a temp dir, with a Manager the test closes at the end.
func execTurn(t *testing.T) (*tools.Registry, context.Context, string) {
	t.Helper()
	m := unifiedexec.NewManager()
	t.Cleanup(m.Close)
	dir := t.TempDir()
	ctx := tools.WithTurn(t.Context(), tools.Turn{Cwd: dir, Terminals: m,
		Truncation: models.TruncationPolicy{Mode: models.Tokens, Limit: 10_000}})
	return tools.MustRegistry(tools.ExecCommand(), tools.WriteStdin()), ctx, dir
}

func call(name, args string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: "call_1", Name: name, Arguments: args}
}

// header matches the start of an answer: Codex's header, the times and
// the chunk made up.
func header(status string) *regexp.Regexp {
	return regexp.MustCompile(`^Chunk ID: [0-9a-f]{6}\nWall time: \d+\.\d{4} seconds\n` +
		regexp.QuoteMeta(status) + `\nOriginal token count: \d+\nOutput:\n`)
}

func TestExecCommandRunsInTheTurnsDir(t *testing.T) {
	r, ctx, dir := execTurn(t)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, ok := r.RunCall(ctx, call("exec_command", `{"cmd":"pwd -P; exit 2","workdir":"sub"}`))
	if !ok || !header("Process exited with code 2").MatchString(out) {
		t.Fatalf("got %q, %v", out, ok)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(dir, "sub"))
	if !strings.HasSuffix(out, "Output:\n"+want+"\n") {
		t.Errorf("ran elsewhere: %q", out)
	}
}

func TestExecCommandYieldsThenWriteStdinInterrupts(t *testing.T) {
	r, ctx, _ := execTurn(t)
	out, ok := r.RunCall(ctx, call("exec_command", `{"cmd":"echo started; sleep 30","yield_time_ms":300}`))
	if !ok || !header("Process running with session ID 1000").MatchString(out) || !strings.HasSuffix(out, "Output:\nstarted\n") {
		t.Fatalf("got %q", out)
	}
	out, ok = r.RunCall(ctx, call("write_stdin", `{"session_id":1000,"chars":"\u0003","yield_time_ms":5000}`))
	if !ok || !header("Process exited with code 130").MatchString(out) {
		t.Errorf("after Ctrl-C: %q", out)
	}
}

func TestWriteStdinErrors(t *testing.T) {
	r, ctx, _ := execTurn(t)
	for _, c := range []struct{ args, want string }{
		{`{"session_id":7}`, "error: write_stdin failed: Unknown process id 7"},
		{`{"session_id":"7"}`, "error: the arguments do not fit the schema of write_stdin:"},
	} {
		if out, ok := r.RunCall(ctx, call("write_stdin", c.args)); ok || !strings.HasPrefix(out, c.want) {
			t.Errorf("%s: got %q, %v", c.args, out, ok)
		}
	}
	if out, _ := r.RunCall(ctx, call("exec_command", `{"cmd":"sleep 30","yield_time_ms":250}`)); !strings.Contains(out, "session ID 1000") {
		t.Fatalf("got %q", out)
	}
	out, ok := r.RunCall(ctx, call("write_stdin", `{"session_id":1000,"chars":"yes\n"}`))
	if ok || out != "error: write_stdin failed: stdin is closed for this session; rerun exec_command with tty=true to keep stdin open" {
		t.Errorf("writing text: %q, %v", out, ok)
	}
	out, ok = r.RunCall(ctx, call("exec_command", `{"cmd":"true","yield_time_ms":-1}`))
	if ok || !strings.HasPrefix(out, "error: arguments are not valid JSON: ") {
		t.Errorf("a negative yield: %q, %v", out, ok)
	}
	out, ok = r.RunCall(t.Context(), call("exec_command", `{"cmd":"true"}`)) // no Turn
	if ok || out != "error: this session runs no commands" {
		t.Errorf("no Terminals: %q, %v", out, ok)
	}
}

func TestExecCommandStoppedSaysTheSession(t *testing.T) {
	r, ctx, _ := execTurn(t)
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond) // the user stops the turn
	defer cancel()
	out, ok := r.RunCall(ctx, call("exec_command", `{"cmd":"sleep 30"}`))
	if !ok || !regexp.MustCompile(`^Wall time: 0\.\d seconds\naborted by user\nProcess running with session ID 1000$`).MatchString(out) {
		t.Errorf("got %q, %v", out, ok)
	}
}

func TestExecCommandCutsItsOutput(t *testing.T) {
	r, ctx, _ := execTurn(t)
	out, _ := r.RunCall(ctx, call("exec_command", `{"cmd":"seq 1 3000","max_output_tokens":10}`))
	if !strings.Contains(out, "Output:\nWarning: truncated output (original token count: 3474)\nTotal output lines: 3000\n\n") ||
		!strings.Contains(out, "tokens truncated") || !strings.HasSuffix(out, "\n3000\n") {
		t.Errorf("max_output_tokens 10: %q", out)
	}
	// The model's policy caps what the call asks for.
	ctx = tools.WithTurn(ctx, tools.Turn{Terminals: tools.TurnOf(ctx).Terminals, Truncation: models.TruncationPolicy{Mode: models.Bytes, Limit: 40}})
	out, _ = r.RunCall(ctx, call("exec_command", `{"cmd":"seq 1 3000","max_output_tokens":100000}`))
	if !strings.Contains(out, "chars truncated") || len(out) > 300 {
		t.Errorf("a 40-byte policy: %q", out)
	}
}

func TestExecToolsRunAlongsideOthers(t *testing.T) {
	r, _, _ := execTurn(t)
	for name, want := range map[string][2]bool{"exec_command": {true, true}, "write_stdin": {true, false}} {
		if got := [2]bool{r.Parallel(name), r.FinishesOnCancel(name)}; got != want {
			t.Errorf("%s: parallel, finishes on cancel = %v, want %v", name, got, want)
		}
	}
	for _, spec := range r.Specs() {
		if spec.Strict || tools.Check(spec) != nil {
			t.Errorf("%s: strict %v, %v", spec.Name, spec.Strict, tools.Check(spec))
		}
	}
}

// TestExecCommandEnv: the command's environment is what the turn's policy
// leaves, with the session's id and the call's. Every variable is made up.
// Lesson 53.
func TestExecCommandEnv(t *testing.T) {
	r, ctx, _ := execTurn(t)
	turn := tools.TurnOf(ctx)
	turn.ThreadID = "th-1"
	turn.Env = shellenv.Env{
		Policy: shellenv.Policy{Exclude: []string{"*_KEY"}},
		Base:   []string{"PATH=/usr/bin:/bin", "DEMO_API_KEY=made-up", "DEMO_REGION=eu-1"},
	}
	ctx = tools.WithTurn(ctx, turn)
	for _, tty := range []string{"false", "true"} {
		out, ok := r.RunCall(ctx, call("exec_command",
			`{"cmd":"echo ${DEMO_API_KEY-unset} $DEMO_REGION $KCODEX_THREAD_ID $KCODEX_TOOL_CALL_ID","tty":`+tty+`}`))
		if !ok || !strings.HasSuffix(strings.TrimSpace(out), "Output:\nunset eu-1 th-1 call_1") {
			t.Errorf("tty %s: got %q, %v", tty, out, ok)
		}
	}
}
