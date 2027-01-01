//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// saidPath is the file that a tool's output says all of it is in.
var saidPath = regexp.MustCompile(` is in (/\S+/[0-9]+\.txt)[:,]`)

// results are the texts of the tools' results in the last request.
func results(h *kcodextest.Harness) (texts []string) {
	ps := h.Prompts()
	for _, it := range ps[len(ps)-1].Input {
		if it.IsToolOutput() {
			text := it.Output
			for _, p := range it.OutputParts {
				text += p.Text
			}
			texts = append(texts, text)
		}
	}
	return texts
}

// TestAllOfItIsSaved goes through what can hand the model a text of any length,
// as TestNothingBigGetsIn does: the model is told of one file, the file has what
// the tool returned, all of it and nothing else, and the client hears of it. A
// lesson that adds a tool adds a row to both.
func TestAllOfItIsSaved(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.log"), []byte(bigLog), 0o644); err != nil {
		t.Fatal(err)
	}
	many, names := filepath.Join(dir, "many"), ""
	if err := os.Mkdir(many, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 1500 {
		name := fmt.Sprintf("%05d-%s", i, strings.Repeat("n", 100))
		if err := os.WriteFile(filepath.Join(many, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		names += name + "\n"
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
	script := func(o *kcodextest.Options) {
		o.Config.ToolMode = kcodex.ToolModeCodeMode
		o.Config.Tools = append(o.Config.Tools, kcodex.CodeMode(), kcodex.CodeModeWait())
	}
	exec := func(source string) codexapi.Item { return modeltest.CustomCall("c1", "exec", source) }
	goOn := filepath.Join(dir, "go on")
	sh := func(cmd string) string { // in a script
		b, _ := json.Marshal(cmd)
		return `await tools.exec_command({yield_time_ms: 30000, cmd: ` + string(b) + `}); `
	}
	const big = "3400"
	const showIt = "for (let i = 0; i < " + big + "; i++) text(`2031-05-06 07:00:00 INFO worker-7 order=${48213 + i} status=ok took=17ms`);"

	for _, tt := range []struct {
		name    string
		tools   []kcodex.Tool
		with    func(*kcodextest.Options)
		prompt  string
		replies []modeltest.Reply
		want    string
	}{
		{name: "a command", replies: then(call("c1", "exec_command", strings.Replace(run(""), "250", "30000", 1))), want: bigLog},
		{name: "a command that runs on", replies: then(call("c1", "exec_command", run("sleep 1; ")),
			call("c2", "write_stdin", `{"session_id":1000,"chars":"","yield_time_ms":30000}`)), want: bigLog},
		{name: "a directory", replies: then(call("c1", "list_dir", `{"path":"many"}`)), want: names},
		{name: "a tool of the program's own", tools: []kcodex.Tool{own(bigLog, nil)}, replies: then(call("c1", "own", `{}`)), want: bigLog},
		{name: "its error", tools: []kcodex.Tool{own("", errors.New(bigLog))}, replies: then(call("c1", "own", `{}`)), want: "error: " + bigLog},
		{name: "a tool of the client's", with: hosted(kcodex.ToolResult{Text: bigLog}, nil), replies: then(call("c1", "hosted", `{}`)), want: bigLog},
		{name: "in parts, with a picture", with: hosted(kcodex.ToolResult{Parts: []codexapi.ContentPart{codexapi.TextPart(bigLog), picture, codexapi.TextPart("end")}}, nil),
			replies: then(call("c1", "hosted", `{}`)), want: bigLog + "end"},
		{name: "pages from the web", with: func(o *kcodextest.Options) {
			o.Config.WebSearch, o.Config.Searcher = kcodex.WebSearch{Mode: kcodex.WebSearchCached}, findsBigLog{}
			o.Config.Clock = plant{time.Date(2031, 5, 6, 7, 8, 9, 0, time.UTC)}
		}, replies: then(search), want: "Fetched on 2031-05-06; \"today\" and \"ago\" below count from that day.\n\n" + bigLog},
		{name: "a script shows it", with: script, replies: then(exec(showIt)), want: strings.TrimSuffix(bigLog, "\n")},
		// Not before the second answer: what is there when the first one is
		// given, that one has.
		{name: "a script shows it later", with: script, replies: then(exec("yield_control(); "+sh("i=0; until [ -e '"+goOn+"' ] || [ $i -ge 3000 ]; do i=$((i+1)); sleep 0.02; done")+showIt),
			modeltest.CustomCall("c2", "exec", sh("touch '"+goOn+"'")), call("c3", "wait", `{"cell_id":"1"}`)), want: strings.TrimSuffix(bigLog, "\n")},
		{name: "a script shows a command's", with: script, replies: then(exec(`text((await tools.exec_command(` + strings.Replace(run(""), "250", "30000", 1) + `)).output)`)), want: bigLog},
	} {
		t.Run(tt.name, func(t *testing.T) {
			outputs := filepath.Join(t.TempDir(), "tool_outputs")
			o := kcodextest.Options{Layer: kcodextest.Layers[len(kcodextest.Layers)-1], Timeout: time.Minute,
				Config: kcodex.Config{ModelName: "gpt-6-luna", OutputsDir: outputs,
					BypassApprovals: true, Tools: append(tt.tools, kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.ReadFile(root), kcodex.ListDir(root))}}
			if tt.with != nil {
				tt.with(&o)
			}
			h := kcodextest.NewWith(t, o, append(tt.replies, modeltest.Answer("好。"))...)
			if _, err := h.Run("看看"); err != nil {
				t.Fatal(err)
			}
			var said []string
			for _, text := range results(h) {
				for _, m := range saidPath.FindAllStringSubmatch(text, -1) {
					said = append(said, m[1])
				}
				if !excerpt.Fits(text, excerpt.Gate(excerpt.InTokens(excerpt.Default))) || strings.Count(text, " tokens truncated…") > 1 {
					t.Errorf("%d tokens went in, cut %d times", excerpt.Tokens(text), strings.Count(text, " tokens truncated…"))
				}
			}
			if len(said) != 1 || filepath.Dir(said[0]) != filepath.Join(outputs, h.Session.ID()) {
				t.Fatalf("the model is told of %q", said)
			}
			if b, err := os.ReadFile(said[0]); err != nil || string(b) != tt.want {
				t.Errorf("%v: %d bytes in the file, want %d: %.200q", err, len(b), len(tt.want), b)
			}
			told := h.WaitFor("the news that it was cut", func(ev kcodex.Event) bool { _, ok := ev.(kcodex.OutputCut); return ok }).(kcodex.OutputCut)
			if told.File != said[0] || told.NotSaved != "" {
				t.Errorf("the client is told %+v", told)
			}
			if es, err := os.ReadDir(filepath.Dir(said[0])); err != nil || len(es) != 1 {
				t.Errorf("%v: %v on disk", err, es)
			}
			// Nothing is kept of the session: that goes too.
			if err := h.Session.Close(); err != nil {
				t.Fatal(err)
			}
			if es, err := os.ReadDir(outputs); err != nil || len(es) != 0 {
				t.Errorf("%v: %v on disk once the session is over", err, es)
			}
		})
	}
}

// TestWithoutAShell: a model that has read_file and no shell is told to look with
// that, finds the middle there, and what it finds is not saved again. Nor is a
// file it reads: it is told that the file has all of it. A model that has
// neither is told nothing, and nothing is saved.
func TestWithoutAShell(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.log"), []byte(bigLog), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	out := bigLog + "ORD-7 FAILED\n" + bigLog
	own := tools.New(codexapi.FunctionTool("own", "x", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
		func(context.Context, struct{}) (string, error) { return out, nil })
	for _, tt := range []struct {
		name  string
		tools []kcodex.Tool
		want  []string // how the results end, PATH for the file
		files int
	}{
		{"read_file", []kcodex.Tool{own, kcodex.ReadFile(root)}, []string{
			"\nAll of it (6,801 lines, 448,813 bytes) is in PATH: read_file searches it (find), or reads a part of it (offset, limit).",
			"\nThe file has all of it: read_file searches it (find), or reads a part of it (offset, limit).",
			"\nThe file has all of it: read_file searches it (find), or reads a part of it (offset, limit).",
			"3401: ORD-7 FAILED\n\n(1 line has it.)"}, 1},
		{"neither", []kcodex.Tool{own}, []string{" took=17ms\n"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			outputs, path := filepath.Join(t.TempDir(), "tool_outputs"), ""
			var got []string
			m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
				if last := p.Input[len(p.Input)-1]; last.IsToolOutput() {
					got = append(got, last.Output)
					if said := saidPath.FindStringSubmatch(last.Output); said != nil && path == "" {
						path = said[1]
					}
				}
				if len(got) == len(tt.want) {
					return modeltest.Answer("好。")
				}
				return modeltest.Calls([]codexapi.Item{
					modeltest.Call("c1", "own", `{}`),
					modeltest.Call("c2", "read_file", `{"path":"big.log"}`),
					modeltest.Call("c3", "read_file", `{"path":"`+path+`"}`),
					modeltest.Call("c4", "read_file", `{"path":"`+path+`","find":"FAILED"}`),
				}[len(got)])
			})
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", OutputsDir: outputs, Tools: tt.tools})
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			defer s.Close()
			if _, err := s.Run(t.Context(), "看看", nil); err != nil {
				t.Fatal(err)
			}
			for i, want := range tt.want {
				if want = strings.ReplaceAll(want, "PATH", path); !strings.HasSuffix(got[i], want) {
					t.Errorf("%d. %s\nwant it to end in %s", i, got[i][max(0, len(got[i])-400):], want)
				}
			}
			if es, _ := os.ReadDir(filepath.Join(outputs, s.ID())); len(es) != tt.files {
				t.Errorf("%v on disk", es)
			}
		})
	}
}
