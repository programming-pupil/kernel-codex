//go:build darwin || linux

package tools_test

import (
	"strings"
	"testing"
)

// A command gets a terminal only if the call says tty.
func TestExecCommandTTY(t *testing.T) {
	r, ctx, _ := execTurn(t)
	const cmd = `"cmd":"test -t 0 && test -t 1 && test -t 2 && echo a terminal || echo none"`
	for args, want := range map[string]string{
		`{` + cmd + `}`:             "Output:\nnone\n",
		`{` + cmd + `,"tty":false}`: "Output:\nnone\n",
		`{` + cmd + `,"tty":true}`:  "Output:\na terminal\r\n", // a terminal ends its lines so
	} {
		out, ok := r.RunCall(ctx, call("exec_command", args))
		if !ok || !header("Process exited with code 0").MatchString(out) || !strings.HasSuffix(out, want) {
			t.Errorf("%s: got %q, %v", args, out, ok)
		}
	}
}

// The model starts a command that asks, types the answer with
// write_stdin, and reads the echo of it and what the command says to it.
func TestWriteStdinTypes(t *testing.T) {
	r, ctx, _ := execTurn(t)
	out, _ := r.RunCall(ctx, call("exec_command", `{"cmd":"printf 'name? '; read n; echo \"hi $n\"","tty":true,"yield_time_ms":500}`))
	if !header("Process running with session ID 1000").MatchString(out) || !strings.HasSuffix(out, "Output:\nname? ") {
		t.Fatalf("got %q", out)
	}
	out, ok := r.RunCall(ctx, call("write_stdin", `{"session_id":1000,"chars":"Ann\n","yield_time_ms":5000}`))
	if !ok || !header("Process exited with code 0").MatchString(out) || !strings.HasSuffix(out, "Output:\nAnn\r\nhi Ann\r\n") {
		t.Errorf("got %q, %v", out, ok)
	}
}

// Input the command does not read: the model hears how much of it the
// terminal took.
func TestWriteStdinSaysWhatWasNotTaken(t *testing.T) {
	r, ctx, _ := execTurn(t)
	if out, _ := r.RunCall(ctx, call("exec_command", `{"cmd":"sleep 30","tty":true,"yield_time_ms":250}`)); !strings.Contains(out, "session ID 1000") {
		t.Fatalf("got %q", out)
	}
	lines := strings.Repeat(strings.Repeat("x", 99)+`\n`, 1000) // more than any terminal holds
	out, ok := r.RunCall(ctx, call("write_stdin", `{"session_id":1000,"chars":"`+lines+`"}`))
	if ok || !strings.HasPrefix(out, "error: write_stdin failed: the command took ") ||
		!strings.HasSuffix(out, " of the 100000 bytes, and is not reading its input") {
		t.Errorf("got %q, %v", out, ok)
	}
}
