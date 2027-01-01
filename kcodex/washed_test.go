//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/wash"
)

// install is what a command writes that shows how far it is, in color, and fails
// the same way over and over.
var install = func() string {
	var b strings.Builder
	b.WriteString("Installing 7 packages\n")
	for i := range 101 {
		fmt.Fprintf(&b, "\r\x1b[2K\x1b[36mtill-ui\x1b[0m [%-20s] %3d%%", strings.Repeat("#", i/5), i)
	}
	b.WriteString("\r\x1b[2K\x1b[32m+\x1b[0m till-ui\n")
	b.WriteString(strings.Repeat("  retry: connection refused\n", 60) + "店 48213 done\n")
	return b.String()
}()

type finds string

func (f finds) Search(context.Context, codexapi.SearchRequest) (*codexapi.SearchReply, error) {
	return &codexapi.SearchReply{Output: string(f)}, nil
}

// TestWhatIsWashed goes through what can hand the model a text: what a command
// wrote it reads washed, however it was asked for, and what a script shows it.
// What a file has, or another tool returned, it reads as it is: it is to write a
// patch from the one, and kcodex does not know what the other is. A lesson that
// adds a tool adds a row.
func TestWhatIsWashed(t *testing.T) {
	const retry = "  retry: connection refused\n"
	seen := "Installing 7 packages\n+ till-ui\n" + retry + wash.Note(1, 60) + "店 48213 done\n"
	inColor := seen + "\n" + wash.InColor

	dir := t.TempDir()
	log := filepath.Join(dir, "install.log")
	if err := os.WriteFile(log, []byte(install), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	args := func(kv ...any) string {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	own := func(out string, err error) kcodex.Tool {
		return tools.New(codexapi.FunctionTool("own", "x", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
			func(context.Context, struct{}) (string, error) { return out, err })
	}
	script := func(o *kcodextest.Options) { o.Config.ToolMode = kcodex.ToolModeCodeMode }
	search := modeltest.Call("c1", "run", `{"search_query":[{"q":"x"}]}`)
	search.Namespace = "web"
	exec := func(source string) codexapi.Item { return modeltest.CustomCall("c1", "exec", source) }
	cat := args("cmd", "cat '"+log+"'", "yield_time_ms", 30000)

	for _, tt := range []struct {
		name  string
		with  func(*kcodextest.Options)
		calls []codexapi.Item
		want  string // the end of the last result
		raw   string // the same, with washed_outputs off; "": want
	}{
		{name: "a command", calls: []codexapi.Item{modeltest.Call("c1", "exec_command", cat)}, want: "Output:\n" + inColor, raw: "Output:\n" + install},
		{name: "a command that runs on", calls: []codexapi.Item{
			modeltest.Call("c1", "exec_command", args("cmd", "read x; cat '"+log+"'", "tty", true, "yield_time_ms", 250)),
			modeltest.Call("c2", "write_stdin", args("session_id", 1000, "chars", "go\n", "yield_time_ms", 30000))},
			want: "Output:\ngo\r\n" + strings.ReplaceAll(strings.ReplaceAll(seen, "\n", "\r\n"), "]\r\n", "]\n") + "\n" + wash.InColor,
			raw:  "Output:\ngo\r\n" + strings.ReplaceAll(install, "\n", "\r\n")},
		{name: "a script shows a command's", with: script, calls: []codexapi.Item{exec("text((await tools.exec_command(" + cat + ")).output)")},
			want: "Output:\n" + inColor, raw: "Output:\n" + install},
		{name: "a script works on a command's", with: script, calls: []codexapi.Item{exec("const s = (await tools.exec_command(" + cat + ")).output; " +
			`text([s.length, s.split("\r").length, s.split("\u001b[36m").length, s.split("refused").length].join(" "))`)},
			want: fmt.Sprintf("Output:\n%d 103 102 61", len([]rune(install)))},
		{name: "a script shows a file", with: script, calls: []codexapi.Item{exec(`text(await tools.read_file({path: "install.log"}))`)},
			want: "Output:\n" + inColor, raw: "Output:\n" + install},
		{name: "a file", calls: []codexapi.Item{modeltest.Call("c1", "read_file", `{"path":"install.log"}`)}, want: install},
		{name: "a tool of the program's own", with: func(o *kcodextest.Options) { o.Config.Tools = append(o.Config.Tools, own(install, nil)) },
			calls: []codexapi.Item{modeltest.Call("c1", "own", `{}`)}, want: install},
		{name: "its error", with: func(o *kcodextest.Options) { o.Config.Tools = append(o.Config.Tools, own("", errors.New(install))) },
			calls: []codexapi.Item{modeltest.Call("c1", "own", `{}`)}, want: "error: " + install},
		{name: "a tool of the client's", with: func(o *kcodextest.Options) {
			o.Start = kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{kcodex.DynamicFunction("hosted", "x", `{"type":"object","properties":{}}`)}}
			o.Config.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
				return kcodex.ToolResult{Text: install}, nil
			}
		}, calls: []codexapi.Item{modeltest.Call("c1", "hosted", `{}`)}, want: install},
		{name: "pages from the web", with: func(o *kcodextest.Options) {
			o.Config.WebSearch, o.Config.Searcher = kcodex.WebSearch{Mode: kcodex.WebSearchCached}, finds(install)
			o.Config.Clock = plant{time.Date(2031, 5, 6, 7, 8, 9, 0, time.UTC)}
		}, calls: []codexapi.Item{search}, want: "count from that day.\n\n" + install},
	} {
		for _, off := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, off %v", tt.name, off), func(t *testing.T) {
				o := kcodextest.Options{Layer: kcodextest.Layers[len(kcodextest.Layers)-1], Timeout: time.Minute,
					Config: kcodex.Config{ModelName: "gpt-6-luna", Features: map[string]bool{"washed_outputs": !off},
						BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.ReadFile(root), kcodex.CodeMode(), kcodex.CodeModeWait()}}}
				if tt.with != nil {
					tt.with(&o)
				}
				var replies []modeltest.Reply
				for _, c := range tt.calls {
					replies = append(replies, modeltest.Calls(c))
				}
				h := kcodextest.NewWith(t, o, append(replies, modeltest.Answer("好。"))...)
				if _, err := h.Run("看看"); err != nil {
					t.Fatal(err)
				}
				want := tt.want
				if off && tt.raw != "" {
					want = tt.raw
				}
				rs := results(h)
				if got := rs[len(rs)-1]; !strings.HasSuffix(got, want) {
					t.Errorf("the model reads …%q\nwant %q", got[max(0, len(got)-len(want)-40):], want)
				}
			})
		}
	}
}
