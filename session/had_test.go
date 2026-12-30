package session

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/userinput"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// TestHadOf: what printed a saved output, for each way there is to have printed one, and
// where a picture is, for each way it can have come. Where the conversation does not say,
// it is told of all the same.
func TestHadOf(t *testing.T) {
	home := t.TempDir()
	cfg := saves(modeltest.New(t), filepath.Join(home, spill.SubDir))
	cfg.Cwd, cfg.ImageGen = home, imagegen.Config{Dir: filepath.Join(home, "made")}
	cfg.Engine.Tools = append(cfg.Engine.Tools, codexapi.Tool{Type: "function", Name: "view_image"})
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	tc := s.turnContext("9", &permit{})
	tc.setUp(tc.cfg.model(), func(error) {})
	saved := func() (note, path string) {
		k, note, _ := tc.saving.keep(strings.Repeat("x\n", 40_000), excerpt.InTokens(excerpt.Default))
		return "Output:\nx\n" + note, k.Path
	}
	calls := func(name, args string) codexapi.Item {
		return codexapi.Item{Type: "function_call", CallID: name + args, Name: name, Arguments: args}
	}
	script := codexapi.Item{Type: "custom_tool_call", CallID: "s", Name: "exec", Input: "text(1);\ntools.view_image({ path: 'b.png' })"}
	started := []codexapi.Item{calls("exec_command", `{"cmd":"make"}`), codexapi.ToolOutput(calls("exec_command", `{"cmd":"make"}`), "Process running with session ID 1007\nOutput:\n"),
		script, codexapi.ToolOutput(script, "Script running with cell ID 3\nOutput:\n")}
	tool := codexapi.Item{Type: "function_call", CallID: "n", Namespace: "orders", Name: "list", Arguments: "{}"}
	for _, tt := range []struct {
		name string
		call codexapi.Item
		of   string
	}{
		{"a command", calls("exec_command", `{"cmd":"ls -R"}`), `"ls -R"`},
		{"a command polled", calls("write_stdin", `{"session_id":1007}`), `"make"`},
		{"one from before the summary", calls("write_stdin", `{"session_id":1001}`), "a command"},
		{"a script", script, `the script "text(1); tools.view_image({ path: 'b.png' })"`},
		{"a script in a function's arguments", calls("exec", `{"code":"text(2)"}`), `the script "text(2)"`},
		{"a script waited for", calls("wait", `{"cell_id":"3"}`), `the script "text(1); tools.view_image({ path: 'b.png' })"`},
		{"one from before the summary", calls("wait", `{"cell_id":"1"}`), "a script"},
		{"a tool in a namespace", tool, `orders.list "{}"`},
	} {
		note, path := saved()
		h := tc.had(append(slices.Clone(started), tt.call, codexapi.ToolOutput(tt.call, note)), nil)
		if len(h.Outputs) != 1 || h.Outputs[0].Of != tt.of || h.Outputs[0].Path != path || h.Outputs[0].Lines != 40_000 {
			t.Errorf("%s: %+v, want it to be of %s", tt.name, h.Outputs, tt.of)
		}
	}

	note, _ := saved()
	theirs := fragment.New(fragment.UserShell, "<user_shell_command>\n<command>\nnpm test\n</command>\n<result>\n"+note+"\n</result>\n</user_shell_command>")
	said := codexapi.ScriptNotice(script, 3, note)
	for of, it := range map[string]codexapi.Item{
		`the user's "npm test"`: theirs,
		`the script "text(1); tools.view_image({ path: 'b.png' })"`: hostcontext.Untrusted(fragment.ScriptSays, said.Result().String(), true),
		"a script": hostcontext.Untrusted(fragment.ScriptSays, codexapi.ScriptNotice(script, 1, note).Result().String(), false),
	} {
		if h := tc.had(append(slices.Clone(started), it), nil); len(h.Outputs) != 1 || h.Outputs[0].Of != of {
			t.Errorf("without a call: %+v, want it to be of %s", h.Outputs, of)
		}
	}

	picture := codexapi.ContentPart{Type: "input_image", ImageURL: "data:image/png;base64,AAAA"}
	made := filepath.Join(home, "made", s.ID(), "call_1.png")
	for _, path := range []string{made, filepath.Join(home, "a.png"), filepath.Join(home, "b.png")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	draw := codexapi.Item{Type: "function_call", CallID: "d", Namespace: tools.ImageGenNamespace, Name: tools.ImageGenName, Arguments: "{}"}
	sent := userinput.Input{{Path: filepath.Join(home, "a.png"), Image: []byte("a")}}.Message()
	for of, items := range map[string][]codexapi.Item{
		fmt.Sprintf("the user sent %q", filepath.Join(home, "a.png")): {sent},
		`"a.png"`: {calls("view_image", `{"path":"a.png"}`), codexapi.ToolResult(calls("view_image", `{"path":"a.png"}`), codexapi.Result{Parts: []codexapi.ContentPart{picture}})},
		`"b.png"`: append(slices.Clone(started), calls("wait", `{"cell_id":"3"}`), codexapi.ToolResult(calls("wait", `{"cell_id":"3"}`), codexapi.Result{Parts: []codexapi.ContentPart{picture}})),
		fmt.Sprintf("made by image_gen.imagegen %q", made): {draw, codexapi.ToolResult(draw, codexapi.Result{Parts: []codexapi.ContentPart{picture, codexapi.TextPart(fmt.Sprintf("Saved to %q. To change", made))}})},
	} {
		h := tc.had(items, nil)
		if len(h.Pictures) != 1 || strings.TrimSpace(fmt.Sprintf("%s %q", h.Pictures[0].By, h.Pictures[0].Path)) != of {
			t.Errorf("%+v, want %s", h.Pictures, of)
		}
		if h := tc.had(items, items); h.Pictures != nil {
			t.Errorf("%+v is in the short one too", h.Pictures)
		}
	}

	// A picture nobody had looked at stayed, before the summary; what was told after it is
	// older, and gives way first.
	was := worldstate.Had{MorePictures: 1}
	for i := range worldstate.MostHad {
		path := filepath.Join(home, fmt.Sprintf("%d.png", i))
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		was.Pictures = append(was.Pictures, worldstate.HadPicture{Path: path})
	}
	look := calls("view_image", `{"path":"a.png"}`)
	items := append([]codexapi.Item{look, codexapi.ToolResult(look, codexapi.Result{Parts: []codexapi.ContentPart{picture}})}, tc.tellHad(was)...)
	want := append(slices.Clone(was.Pictures[1:]), worldstate.HadPicture{Path: "a.png"})
	if h := tc.had(items, nil); !slices.Equal(h.Pictures, want) || h.MorePictures != 2 {
		t.Errorf("%d and %+v, want 2 and %+v", h.MorePictures, h.Pictures, want)
	}
}
