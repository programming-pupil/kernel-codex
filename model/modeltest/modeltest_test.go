package modeltest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// failures stands in for *testing.T to catch the failures the fake
// reports; any other method of testing.TB would panic.
type failures struct {
	testing.TB
	errs     []string
	cleanups []func()
}

func (f *failures) Helper() {}
func (f *failures) Errorf(format string, args ...any) {
	f.errs = append(f.errs, fmt.Sprintf(format, args...))
}
func (f *failures) Cleanup(fn func()) { f.cleanups = append(f.cleanups, fn) }
func (f *failures) end() {
	for _, fn := range f.cleanups {
		fn()
	}
}

func ask(t *testing.T, m model.Model, input ...codexapi.Item) (*codexapi.Response, error) {
	t.Helper()
	s, err := m.Stream(context.Background(), model.Prompt{Model: "fake", Input: input})
	if err != nil {
		return nil, err
	}
	return model.Collect(s)
}

// The script answers in order, and the fake keeps what it was asked.
func TestScript(t *testing.T) {
	m := New(t,
		Calls(Call("call_1", "read_file", `{"path":"go.mod"}`)),
		Answer("不会。"),
	)
	q := codexapi.UserMessage("降到 1.21 会怎样？")
	first, err := ask(t, m, q)
	if err != nil {
		t.Fatal(err)
	}
	calls := first.FunctionCalls()
	if len(calls) != 1 || calls[0].CallID != "call_1" || calls[0].Name != "read_file" {
		t.Fatalf("calls = %+v", calls)
	}
	input := append([]codexapi.Item{q}, first.Output...)
	input = append(input, codexapi.FunctionCallOutput("call_1", "go 1.25"))
	second, err := ask(t, m, input...)
	if err != nil {
		t.Fatal(err)
	}
	if second.FinalAnswer() != "不会。" {
		t.Errorf("answer = %q", second.FinalAnswer())
	}

	prompts := m.Prompts()
	if len(prompts) != 2 || len(prompts[0].Input) != 1 || len(prompts[1].Input) != 3 {
		t.Fatalf("prompts = %+v", prompts)
	}
	// What was recorded is a copy: changing the engine's slices later
	// changes nothing.
	input[2].Output = "changed"
	if got := m.Prompts()[1].Input[2].Output; got != "go 1.25" {
		t.Errorf("recorded output = %q, want go 1.25", got)
	}
}

// Calls and results that do not pair up get the API's 400, and use no reply.
func TestPairing(t *testing.T) {
	m := New(t, Answer("好"))
	call := Call("call_1", "read_file", `{}`)
	tests := []struct {
		name  string
		input []codexapi.Item
		want  string
	}{
		{"a call without its result", []codexapi.Item{call},
			"HTTP 400 invalid_request_error: No tool output found for function call call_1."},
		{"a result without its call", []codexapi.Item{codexapi.FunctionCallOutput("call_2", "?")},
			"HTTP 400 invalid_request_error: No tool call found for function call output with call_id call_2."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ask(t, m, tt.input...)
			var apiErr *codexapi.APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || err.Error() != tt.want {
				t.Errorf("err = %v, want %s", err, tt.want)
			}
		})
	}
	if _, err := ask(t, m, call, codexapi.FunctionCallOutput("call_1", "ok")); err != nil {
		t.Errorf("a paired call was refused: %v", err)
	}
	if n := len(m.Prompts()); n != 3 {
		t.Errorf("recorded %d prompts, want 3 (refused ones too)", n)
	}
}

// One prompt more than the script, or a reply left over, fails the test.
func TestScriptCount(t *testing.T) {
	f := &failures{}
	m := New(f, Answer("一"))
	if _, err := ask(t, m); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(t, m); err == nil {
		t.Error("a second prompt got a reply")
	}
	f.end()
	if len(f.errs) != 1 || !strings.Contains(f.errs[0], "prompt 2 has no reply: the script has 1") {
		t.Errorf("failures = %q", f.errs)
	}

	f = &failures{}
	New(f, Answer("一"), Answer("二"))
	f.end()
	if len(f.errs) != 1 || !strings.Contains(f.errs[0], "2 of 2 scripted replies were never asked for") {
		t.Errorf("failures = %q", f.errs)
	}
}

// Replies a real model will not give on cue.
func TestBadReplies(t *testing.T) {
	limit := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Rate limit reached."}
	cut := Reply{Events: []codexapi.Event{
		codexapi.Created{ResponseID: "resp_1"},
		codexapi.OutputItemDone{Item: Message("final_answer", "答到一半")},
	}}
	m := New(t, Fail(limit), cut)
	if _, err := ask(t, m); !errors.Is(err, limit) {
		t.Errorf("err = %v, want the 429", err)
	}
	if _, err := ask(t, m); !errors.Is(err, model.ErrStreamClosed) {
		t.Errorf("err = %v, want %v", err, model.ErrStreamClosed)
	}
}

// NewFunc works out the reply from the prompt.
func TestNewFunc(t *testing.T) {
	m := NewFunc(t, func(n int, p model.Prompt) Reply {
		return Answer(fmt.Sprintf("第 %d 个请求，%d 条", n, len(p.Input)))
	})
	r, err := ask(t, m, codexapi.UserMessage("a"), codexapi.UserMessage("b"))
	if err != nil {
		t.Fatal(err)
	}
	if r.FinalAnswer() != "第 1 个请求，2 条" {
		t.Errorf("answer = %q", r.FinalAnswer())
	}
}

func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewFunc(t, func(int, model.Prompt) Reply { return Answer("?") })
	if _, err := m.Stream(ctx, model.Prompt{}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestRecorded(t *testing.T) {
	r := Recorded(t, "../../codexapi/testdata/chat_reply2_answer.json")
	m := New(t, r)
	got, err := ask(t, m)
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalAnswer() == "" || got.Usage == nil || got.Usage.InputTokens != 787 {
		t.Errorf("reply = %+v", got)
	}
}
