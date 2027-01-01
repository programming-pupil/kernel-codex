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
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// bigLog is 90,000 tokens or so, nine times what a model keeps. No two lines of
// it are the same: those the model would get once (Lesson 93).
var bigLog = func() string {
	var b strings.Builder
	for i := range 3400 {
		fmt.Fprintf(&b, "2031-05-06 07:00:00 INFO worker-7 order=%d status=ok took=17ms\n", 48213+i)
	}
	return b.String()
}()

type findsBigLog struct{}

func (findsBigLog) Search(context.Context, codexapi.SearchRequest) (*codexapi.SearchReply, error) {
	return &codexapi.SearchReply{Output: bigLog}, nil
}

// TestNothingBigGetsIn goes through everything that can hand the model a text
// of any length, a tool of kcodex's or of somebody else's, what it returns and
// what it says went wrong: in the request that follows, no result is longer
// than the model's catalog entry says. Up to Lesson 90 nine of these
// fifteen went as they were. A lesson that adds a tool adds a row.
func TestNothingBigGetsIn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.log"), []byte(bigLog), 0o644); err != nil {
		t.Fatal(err)
	}
	many := filepath.Join(dir, "many")
	if err := os.Mkdir(many, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 1500 {
		if err := os.WriteFile(filepath.Join(many, fmt.Sprintf("%05d-%s", i, strings.Repeat("n", 100))), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	call := modeltest.Call
	then := func(calls ...codexapi.Item) (rs []modeltest.Reply) {
		for _, c := range calls {
			rs = append(rs, modeltest.Calls(c))
		}
		return rs
	}
	own := func(out string, err error) kcodex.Tool {
		return tools.New(codexapi.FunctionTool("own", "x", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
			func(context.Context, struct{}) (string, error) { return out, err })
	}
	hosted := func(r kcodex.ToolResult, err error) func(*kcodextest.Options) {
		return func(o *kcodextest.Options) {
			o.Start = kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{kcodex.DynamicFunction("hosted", "x", `{"type":"object","properties":{}}`)}}
			o.Config.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) { return r, err }
		}
	}
	search := call("c1", "run", `{"search_query":[{"q":"x"}]}`)
	search.Namespace = "web"
	picture := codexapi.ImagePart("data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==")
	run := func(cmd string) string {
		b, _ := json.Marshal(cmd + "cat '" + filepath.Join(dir, "big.log") + "'")
		return `{"yield_time_ms":250,"cmd":` + string(b) + `}`
	}
	shell := []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin()}
	script := func(o *kcodextest.Options) {
		o.Config.ToolMode = kcodex.ToolModeCodeMode
		o.Config.Tools = []kcodex.Tool{kcodex.ReadFile(root), kcodex.CodeMode(), kcodex.CodeModeWait()}
	}
	exec := func(source string) codexapi.Item { return modeltest.CustomCall("c1", "exec", source) }
	const readIt = `await tools.read_file({path: "big.log"})`

	for _, tt := range []struct {
		name     string
		tools    []kcodex.Tool
		with     func(*kcodextest.Options)
		replies  []modeltest.Reply
		pictures int
	}{
		{name: "a command", tools: shell, replies: then(call("c1", "exec_command", strings.Replace(run(""), "250", "30000", 1)))},
		{name: "a command that runs on", tools: shell, replies: then(call("c1", "exec_command", run("sleep 1; ")),
			call("c2", "write_stdin", `{"session_id":1000,"chars":"","yield_time_ms":30000}`))},
		{name: "a file", replies: then(call("c1", "read_file", `{"path":"big.log"}`))},
		{name: "a directory", replies: then(call("c1", "list_dir", `{"path":"many"}`))},
		{name: "a tool of the program's own", tools: []kcodex.Tool{own(bigLog, nil)}, replies: then(call("c1", "own", `{}`))},
		{name: "its error", tools: []kcodex.Tool{own("", errors.New(bigLog))}, replies: then(call("c1", "own", `{}`))},
		{name: "no such tool", replies: then(call("c1", strings.Repeat("no_such_tool_", 10_000), `{}`))},
		{name: "a tool of the client's", with: hosted(kcodex.ToolResult{Text: bigLog}, nil), replies: then(call("c1", "hosted", `{}`))},
		{name: "in parts, with a picture", with: hosted(kcodex.ToolResult{Parts: []codexapi.ContentPart{codexapi.TextPart(bigLog), picture, codexapi.TextPart(bigLog)}}, nil),
			replies: then(call("c1", "hosted", `{}`)), pictures: 1},
		{name: "its error, too", with: hosted(kcodex.ToolResult{}, errors.New(bigLog)), replies: then(call("c1", "hosted", `{}`))},
		{name: "pages from the web", with: func(o *kcodextest.Options) {
			o.Config.WebSearch, o.Config.Searcher = kcodex.WebSearch{Mode: kcodex.WebSearchCached}, findsBigLog{}
		}, replies: then(search)},
		{name: "what the user answers", with: func(o *kcodextest.Options) {
			o.Config.Ask = func(context.Context, kcodex.AskRequest) (kcodex.Answers, error) {
				return kcodex.Answers{"q": {bigLog}}, nil
			}
		}, replies: then(call("c1", "request_user_input", `{"questions":[{"id":"q","header":"h","question":"?","options":[{"label":"a","description":"b"},{"label":"c","description":"d"}]}]}`))},
		{name: "a script shows it", with: script, replies: then(exec("text(" + readIt + ")"))},
		{name: "a script fails with it", with: script, replies: then(exec("throw new Error(" + readIt + ")"))},
		{name: "a script shows it later", with: script, replies: then(exec("yield_control(); text("+readIt+")"), call("c2", "wait", `{"cell_id":"1"}`))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := kcodextest.Options{Layer: kcodextest.Layers[len(kcodextest.Layers)-1], Timeout: time.Minute,
				Config: kcodex.Config{ModelName: "gpt-6-luna", BypassApprovals: true, Tools: append(tt.tools, kcodex.ReadFile(root), kcodex.ListDir(root))}}
			if tt.with != nil {
				tt.with(&o)
			}
			h := kcodextest.NewWith(t, o, append(tt.replies, modeltest.Answer("好。"))...)
			if _, err := h.Run("看看"); err != nil {
				t.Fatal(err)
			}
			ps := h.Prompts()
			most, cut, pictures := excerpt.Gate(excerpt.InTokens(excerpt.Default)), 0, 0
			for _, it := range ps[len(ps)-1].Input {
				if !it.IsToolOutput() {
					continue
				}
				text := it.Output
				for _, p := range it.OutputParts {
					if text += p.Text; p.ImageURL != "" {
						pictures++
					}
				}
				if !excerpt.Fits(text, most) {
					t.Errorf("%d tokens of it went in: %.200q", excerpt.Tokens(text), text)
				}
				cut += strings.Count(text, " tokens truncated…")
				if n := strings.Count(text, "Warning: truncated output"); n > 1 {
					t.Errorf("it says %d times how much there was: %.300q", n, text)
				}
			}
			if pictures != tt.pictures {
				t.Errorf("%d pictures went in, want %d", pictures, tt.pictures)
			}
			if tt.name == "a script fails with it" {
				return // an error is cut shorter, in words of its own
			}
			if cut != 1 {
				t.Errorf("it was cut %d times", cut)
			}
			if !strings.Contains(h.Timeline(), "the model gets ") {
				t.Fatal("the client is not told")
			}
			told := h.WaitFor("the news that it was cut", func(ev kcodex.Event) bool { _, ok := ev.(kcodex.OutputCut); return ok }).(kcodex.OutputCut)
			if told.Read > excerpt.Default || told.Of < 3*excerpt.Default {
				t.Errorf("the client is told %+v", told)
			}
		})
	}
}

// TestWhoDecidesHowMuch: the catalog says how much a model keeps of a tool's
// output, tool_output_token_limit puts another number in its place, and
// max_output_tokens, in a call, can only ask for less. A tool that takes no such
// number has the first two.
func TestWhoDecidesHowMuch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.log"), []byte(bigLog), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	for _, tt := range []struct {
		name          string
		config, asked int64 // 0: not said
		want          int
	}{
		{"the catalog", 0, 0, 10_000},
		{"the config, less", 700, 0, 700},
		{"the config, more", 15_000, 0, 15_000},
		{"the call, less", 0, 300, 300},
		{"the call, more", 0, 50_000, 10_000},
		{"the call, more than the config", 700, 5000, 700},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{"cmd": "cat '" + filepath.Join(dir, "big.log") + "'"}
			if tt.asked > 0 {
				args["max_output_tokens"] = tt.asked
			}
			b, _ := json.Marshal(args)
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.Layers[len(kcodextest.Layers)-1], Timeout: time.Minute,
				Config: kcodex.Config{ModelName: "gpt-6-luna", BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.ReadFile(root)},
					ModelOverrides: models.Overrides{ToolOutputTokenLimit: tt.config}}},
				modeltest.Calls(modeltest.Call("c1", "exec_command", string(b)), modeltest.Call("c2", "read_file", `{"path":"big.log"}`)), modeltest.Answer("好。"))
			if _, err := h.Run("看看"); err != nil {
				t.Fatal(err)
			}
			ps := h.Prompts()
			in := ps[len(ps)-1].Input
			file := excerpt.Default
			if tt.config > 0 {
				file = int(tt.config)
			}
			for i, want := range []int{tt.want, file} {
				if n := excerpt.Tokens(in[len(in)-2+i].Output); n < want || n > want+100 {
					t.Errorf("result %d has %d tokens, want %d and a few lines", i+1, n, want)
				}
			}
		})
	}
}
