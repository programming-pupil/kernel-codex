package main

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/spend"
)

// TestExecPrinterSteps feeds the printer a turn's events and checks what a
// user sees: what the model said, each tool as it starts and as it ends,
// the first lines of a result, an error in full, and the tokens.
func TestExecPrinterSteps(t *testing.T) {
	var buf bytes.Buffer
	p := &execPrinter{w: &buf}
	reasoning := codexapi.Item{Type: "reasoning", Summary: []codexapi.ContentPart{{Type: "summary_text", Text: "**Looking at the tools**"}}}
	list := modeltest.Call("call_1", "list_dir", `{"path":"tools"}`)
	read := modeltest.Call("call_2", "read_file", `{"path":"tools/nope.go"}`)
	usage := func(in, cached, out int) *codexapi.Usage {
		u := &codexapi.Usage{InputTokens: in, OutputTokens: out}
		u.InputTokensDetails.CachedTokens = cached
		return u
	}
	for _, ev := range []engine.Event{
		engine.RequestSent{N: 1},
		engine.ReplyReceived{N: 1, FollowUp: true, Reply: &codexapi.Response{Usage: usage(1200, 0, 80),
			Output: []codexapi.Item{reasoning, modeltest.Message("commentary", "我先列出 tools 目录。"), list, read}}},
		engine.ToolStarted{Call: list},
		engine.ToolDone{Call: list, Output: "list_dir.go\nread_file.go\nregistry.go\ntool.go\ntool_test.go\n"},
		engine.ToolStarted{Call: read},
		engine.ToolDone{Call: read, Output: "error: open tools/nope.go: no such file or directory"},
		engine.RequestSent{N: 2},
		engine.ReplyReceived{N: 2, Reply: &codexapi.Response{Usage: usage(1500, 1024, 40),
			Output: []codexapi.Item{modeltest.Message("final_answer", "有两个工具。")}}},
	} {
		p.print(ev)
	}
	here := spend.Sum([]spend.Entry{{Model: "gpt-6-luna", Counts: spend.Of(usage(1200, 0, 80))}, {Model: "gpt-6-luna", Counts: spend.Of(usage(1500, 1024, 40))}})
	p.spent(here, here, nil)
	got := regexp.MustCompile(` in \d+ms:`).ReplaceAllString(buf.String(), " in Nms:")
	want := `**Looking at the tools**
kcodex
我先列出 tools 目录。
tool
list_dir {"path":"tools"}
 succeeded in Nms:
list_dir.go
read_file.go
registry.go
… +2 lines
tool
read_file {"path":"tools/nope.go"}
 failed in Nms:
error: open tools/nope.go: no such file or directory
kcodex
有两个工具。
tokens used: 1,796 = input 2,700 - cached 1,024 + output 120
cost: $0.00024 for 2 requests
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestExecPrinterRoom: what the model is told of the room is on the screen too: the start of it,
// for the rest says what happens then. Lesson 106.
func TestExecPrinterRoom(t *testing.T) {
	var buf bytes.Buffer
	p := &execPrinter{w: &buf}
	for _, it := range []codexapi.Item{fragment.Low(fragment.LowSummedUp, 1_234), codexapi.DeveloperMessage("别的"), fragment.RoomAgain(20_000)} {
		p.print(engine.InputRecorded{Item: it})
	}
	want := `the model is told: About 1,200 tokens are left in this context window. When it is full, the conversation so far is summ…
the model is told: There is room in this context window again: about 20,000 tokens are left. What was said of it before…
`
	if buf.String() != want {
		t.Errorf("it prints\n%swant\n%s", buf.String(), want)
	}
}

// TestExecPrinterCut: below a result the model got a part of, how much it got,
// whichever comes first, the news of that or the end of the call.
func TestExecPrinterCut(t *testing.T) {
	var buf bytes.Buffer
	p := &execPrinter{w: &buf}
	slow, read, list := modeltest.Call("c1", "exec_command", `{"cmd":"./check.sh"}`), modeltest.Call("c2", "read_file", `{"path":"big.log"}`), modeltest.Call("c3", "list_dir", `{"path":"."}`)
	for _, ev := range []engine.Event{
		engine.ToolStarted{Call: slow}, engine.ToolStarted{Call: read}, engine.ToolStarted{Call: list},
		engine.ToolDone{Call: read, Output: "1\n2\n3\n4\n5\n"}, // done first, and recorded after c1
		engine.OutputCut{CallID: "c1", Cut: codexapi.Cut{Of: 1_227_250, Read: 10_000}},
		engine.OutputCut{CallID: "c2", Cut: codexapi.Cut{Of: 1779, Read: 1000, Lines: 180}, ToFit: true},
		engine.ToolDone{Call: slow, Output: "ok\n"},
		engine.ToolDone{Call: list, Output: "big.log\n"},
	} {
		p.print(ev)
	}
	got := regexp.MustCompile(` in \d+ms:`).ReplaceAllString(buf.String(), " in Nms:")
	want := `tool
exec_command {"cmd":"./check.sh"}
tool
read_file {"path":"big.log"}
tool
list_dir {"path":"."}
tool
read_file {"path":"big.log"}
 succeeded in Nms:
1
2
3
… +2 lines
… read_file: the model got the start and the end: 1,000 of 1,779 tokens (180 lines in all); there is no room for more
tool
exec_command {"cmd":"./check.sh"}
 succeeded in Nms:
ok
… the model got the start and the end: 10,000 of 1,227,250 tokens
tool
list_dir {"path":"."}
 succeeded in Nms:
big.log
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestExecColor: colors go to a terminal only, unless asked for; NO_COLOR
// turns them off.
func TestExecColor(t *testing.T) {
	var file bytes.Buffer
	for _, tt := range []struct {
		mode     string
		terminal bool
		noColor  string
		want     bool
	}{
		{"auto", true, "", true},
		{"auto", false, "", false},
		{"auto", true, "1", false},
		{"always", false, "", true},
		{"never", true, "", false},
	} {
		useTerminal(t, tt.terminal)
		t.Setenv("NO_COLOR", tt.noColor)
		got, err := wantColor(tt.mode, &file)
		if err != nil || got != tt.want {
			t.Errorf("wantColor(%q), terminal %v, NO_COLOR=%q = %v, %v; want %v", tt.mode, tt.terminal, tt.noColor, got, err, tt.want)
		}
	}
	if _, err := wantColor("yes", &file); err == nil {
		t.Error(`wantColor("yes") is not an error`)
	}
	var buf bytes.Buffer
	p := &execPrinter{w: &buf, color: true}
	p.failed(errors.New("stream cut"), nil)
	p.lines("没有颜色的一行", 3) // no codes, no escape
	if got, want := buf.String(), "\x1b[31;1mERROR:\x1b[0m stream cut\n没有颜色的一行\n"; got != want {
		t.Errorf("colored output = %q, want %q", got, want)
	}
}

func TestThousands(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1500: "-1,500"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestExecLongPrompt: the header shows the first ten lines of a long
// prompt; the model gets all of it.
func TestExecLongPrompt(t *testing.T) {
	var buf bytes.Buffer
	(&execPrinter{w: &buf}).header("m", "medium", nil, strings.Repeat("一行\n", 25))
	if !strings.HasSuffix(buf.String(), "一行\n… +15 lines\n") || strings.Count(buf.String(), "一行") != 10 {
		t.Errorf("header:\n%s", buf.String())
	}
}

// TestExecPrinterAborted: a call stopped with the turn is shown as
// aborted, not as succeeded: what it got for a result is no tool's output.
func TestExecPrinterAborted(t *testing.T) {
	var buf bytes.Buffer
	p := &execPrinter{w: &buf}
	call := modeltest.Call("call_1", "list_dir", `{"path":"."}`)
	p.print(engine.ToolStarted{Call: call})
	p.print(engine.ToolDone{Call: call, Output: "aborted by user after 0.1s", Aborted: true})
	got := regexp.MustCompile(` after \d+ms`).ReplaceAllString(buf.String(), " after Nms")
	if want := "tool\nlist_dir {\"path\":\".\"}\n aborted after Nms\n"; got != want {
		t.Errorf("printed:\n%s\nwant:\n%s", got, want)
	}
}

// TestExecPrinterParallel: items are printed as they come (ItemReceived),
// and not again with the whole reply. Two calls run side by side and end
// in the other order: the one whose name is not just above its result gets
// its name printed again, so each result sits under its call.
func TestExecPrinterParallel(t *testing.T) {
	var buf bytes.Buffer
	p := &execPrinter{w: &buf}
	msg := modeltest.Message("commentary", "两个文件一起读。")
	a := modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)
	b := modeltest.Call("call_2", "read_file", `{"path":"Makefile"}`)
	for _, ev := range []engine.Event{
		engine.RequestSent{N: 1},
		engine.ItemReceived{N: 1, Item: msg},
		engine.ItemReceived{N: 1, Item: a},
		engine.ToolStarted{Call: a},
		engine.ItemReceived{N: 1, Item: b},
		engine.ToolStarted{Call: b},
		engine.ToolDone{Call: b, Output: "build:\n"},
		engine.ReplyReceived{N: 1, FollowUp: true, Reply: &codexapi.Response{Output: []codexapi.Item{msg, a, b}}},
		engine.ToolDone{Call: a, Output: "module example\n"},
	} {
		p.print(ev)
	}
	got := regexp.MustCompile(` in \d+ms:`).ReplaceAllString(buf.String(), " in Nms:")
	want := `kcodex
两个文件一起读。
tool
read_file {"path":"go.mod"}
tool
read_file {"path":"Makefile"}
 succeeded in Nms:
build:
tool
read_file {"path":"go.mod"}
 succeeded in Nms:
module example
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
