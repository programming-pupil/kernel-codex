package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// needOf is what is said of a call of t with input, in the turn turn.
func needOf(t *testing.T, tool tools.Tool, input string, turn tools.Turn) approval.Request {
	t.Helper()
	reg, err := tools.NewRegistry(tool)
	if err != nil {
		t.Fatal(err)
	}
	spec := reg.Specs()[0]
	call := codexapi.Item{Type: "function_call", CallID: "c1", Name: spec.Name, Arguments: input}
	switch spec.Type {
	case "namespace":
		call.Namespace, call.Name = spec.Name, spec.Tools[0].Name
	case "custom":
		call = codexapi.Item{Type: "custom_tool_call", CallID: "c1", Name: spec.Name, Input: input}
	case codexapi.ToolSearchTool:
		call.Type = "tool_search_call"
	}
	return reg.Approval(tools.WithTurn(t.Context(), turn), call)
}

// Every tool there is, and what it says of a call: whoever adds one adds it
// here, and has thought of it. One that says nothing is asked about.
func TestNeeds(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	turn := tools.Turn{Cwd: dir, Terminals: unifiedexec.NewManager()}
	host, err := tools.Dynamic([]dynamic.Tool{dynamic.Function("refund", "Pays money back", `{"type":"object","properties":{}}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	own := tools.New(codexapi.FunctionTool("deploy", "", json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)),
		func(context.Context, struct{}) (string, error) { return "", nil })
	broken := tools.New(codexapi.FunctionTool("broken", "", json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)),
		func(context.Context, struct{}) (string, error) { return "", nil })
	for _, c := range []struct {
		tool  tools.Tool
		input string
		want  approval.Need
	}{
		{tools.ExecCommand(), `{"cmd":"ls"}`, approval.Must},
		{tools.ApplyPatch(), `{"input":"*** Begin Patch\n*** Add File: a\n+1\n*** End Patch"}`, approval.Must},
		{tools.ImageGen(root), `{"prompt":"a cat"}`, approval.Ask},
		{host[0], `{}`, approval.Ask},
		{own, `{}`, approval.Ask},
		{tools.Free(own), `{}`, approval.Free},
		{tools.Parallel(tools.Free(own)), `{}`, approval.Free},
		{panics{broken}, `{}`, approval.Must},
		{tools.ReadFile(root), `{"path":"a"}`, approval.Free},
		{tools.ListDir(root), `{"path":"."}`, approval.Free},
		{tools.ViewImage(root), `{"path":"a.png"}`, approval.Free},
		{tools.CurrTime(), `{}`, approval.Free},
		{tools.Sleep(), `{"duration_ms":1000}`, approval.Free},
		{tools.UpdatePlan(), `{"plan":[]}`, approval.Free},
		{tools.RequestUserInput(), `{"questions":[]}`, approval.Free},
		{tools.RequestUserInputAsync(), `{"questions":[]}`, approval.Free},
		{tools.ToolSearch(), `{"query":"x"}`, approval.Free},
		{tools.WebRun(), `{}`, approval.Free},
		{tools.NewContext(), `{}`, approval.Free},
		{tools.GetContextRemaining(), `{}`, approval.Free},
		{tools.CodeMode(), `1`, approval.Free},
		{tools.CodeModeWait(), `{"cell_id":"1"}`, approval.Free},
	} {
		r := needOf(t, c.tool, c.input, turn)
		if r.Need != c.want {
			t.Errorf("%s: %d, want %d", c.tool.Spec().Name, r.Need, c.want)
		}
		if r.Need != approval.Free && (r.Tool == "" || r.Text == "") {
			t.Errorf("%s: nothing to show of it: %+v", c.tool.Spec().Name, r)
		}
	}
}

// One that says nothing of its own, or only that somebody has to be asked, is shown with
// its arguments; "from now on" is for the same arguments, and for a picture, for any.
func TestApprovalOfOthers(t *testing.T) {
	tool := func(name string) tools.Tool {
		return tools.New(codexapi.FunctionTool(name, "", json.RawMessage(`{"type":"object","properties":{"to":{"type":"string"}},"required":["to"],"additionalProperties":false}`)),
			func(context.Context, struct{ To string }) (string, error) { return "", nil })
	}
	for _, own := range []tools.Tool{tool("deploy"), asks{tool("deploy")}} {
		a, b := needOf(t, own, `{"to":"test"}`, tools.Turn{}), needOf(t, own, `{"to":"live"}`, tools.Turn{})
		if a.Tool != "deploy" || a.Text != `{"to":"test"}` || slices.Equal(a.Keys(), b.Keys()) {
			t.Errorf("%+v, %+v", a, b)
		}
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	a, b := needOf(t, tools.ImageGen(root), `{"prompt":"a cat"}`, tools.Turn{}), needOf(t, tools.ImageGen(root), `{"prompt":"a dog"}`, tools.Turn{})
	if !strings.Contains(a.Text, "a cat") || a.Keys() == nil || !slices.Equal(a.Keys(), b.Keys()) {
		t.Errorf("%+v, %+v", a, b)
	}
}

type asks struct{ tools.Tool }

func (asks) Approval(context.Context, tools.Call) approval.Request {
	return approval.Request{Need: approval.Ask}
}

type panics struct{ tools.Tool }

func (panics) Approval(context.Context, tools.Call) approval.Request { panic("no idea") }

// The user reads what will run: the command as it is, the directory it runs in,
// the shell, and the files that are the programs in it.
func TestCommandApproval(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "fix.sh"), []byte("echo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	turn := tools.Turn{Cwd: dir, Terminals: unifiedexec.NewManager(), Shell: usershell.Commands{User: usershell.Shell{Kind: usershell.Zsh, Path: "/bin/zsh"}}}
	r := needOf(t, tools.ExecCommand(), `{"cmd":" sh fix.sh ","workdir":"web","tty":true,"login":false,"justification":"mends it"}`, turn)
	if r.Kind != approval.Command || r.Tool != "exec_command" || r.Text != " sh fix.sh " || r.Dir != filepath.Join(dir, "web") ||
		r.Shell != "/bin/zsh" || r.Login || !r.TTY || r.Reason != "mends it" || len(r.Runs) != 1 || r.Runs[0].Path != filepath.Join(dir, "web", "fix.sh") {
		t.Errorf("%+v", r)
	}
	if r := needOf(t, tools.ExecCommand(), `{"cmd":"ls"}`, turn); !r.Login || r.TTY || r.Dir != dir {
		t.Errorf("%+v", r)
	}
	if r.Home != dir || r.Outside() != nil || r.Unclear {
		t.Errorf("%+v", r)
	}
	// Elsewhere, and a file that nobody can name.
	away := t.TempDir()
	in, _ := json.Marshal(map[string]string{"cmd": "sh $F", "workdir": away})
	if r := needOf(t, tools.ExecCommand(), string(in), turn); r.Home != dir || r.Dir != away || len(r.Outside()) != 1 || !r.Unclear || r.Keys() != nil {
		t.Errorf("%+v", r)
	}
	// The directory the program is in has a name too.
	t.Chdir(dir)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if r := needOf(t, tools.ExecCommand(), `{"cmd":"sh fix.sh","workdir":"web"}`, tools.Turn{Terminals: turn.Terminals, Shell: turn.Shell}); r.Dir != filepath.Join(here, "web") || len(r.Runs) != 1 {
		t.Errorf("%+v", r)
	}
	// What comes to nothing is asked about by nobody.
	turn.NoTTY, turn.Shell.NoLogin = true, true
	for _, in := range []string{`{"cmd":"ls","tty":true}`, `{"cmd":"ls","login":true}`, `{"cmd":7}`, `{`, `{"cmd":"ls","what":1}`,
		`{"cmd":"*** Begin Patch\n*** Add File: a\n+1\n*** End Patch"}`} {
		if r := needOf(t, tools.ExecCommand(), in, turn); r.Need != approval.Free {
			t.Errorf("%s: %+v", in, r)
		}
	}
	turn.Terminals = nil
	if r := needOf(t, tools.ExecCommand(), `{"cmd":"ls"}`, turn); r.Need != approval.Free {
		t.Errorf("no commands here: %+v", r)
	}
}

// A patch names the files it writes, where they really are; the same patch in
// the shell's apply_patch is asked about as the same thing.
func TestPatchApproval(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	turn := tools.Turn{Cwd: dir, Terminals: unifiedexec.NewManager()}
	text := "*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+two\n*** Add File: docs/b.txt\n+x\n*** End Patch"
	in, _ := json.Marshal(map[string]string{"input": text})
	r := needOf(t, tools.ApplyPatch(), string(in), turn)
	want := []string{filepath.Join(dir, "a.txt"), filepath.Join(out, "b.txt")}
	if r.Kind != approval.Patch || r.Text != text || r.Dir != dir || !slices.Equal(r.Paths, want) {
		t.Errorf("%+v\nwant %v", r, want)
	}
	cmd, _ := json.Marshal(map[string]string{"cmd": "apply_patch <<'EOF'\n" + text + "\nEOF", "justification": "why"})
	s := needOf(t, tools.ExecCommand(), string(cmd), turn)
	if s.Kind != approval.Patch || !slices.Equal(s.Keys(), r.Keys()) || s.Reason != "why" {
		t.Errorf("by the shell: %+v", s)
	}
	for _, bad := range []string{"no patch", strings.Replace(text, "-one", "-three", 1)} {
		in, _ := json.Marshal(map[string]string{"input": bad})
		if r := needOf(t, tools.ApplyPatch(), string(in), turn); r.Need != approval.Free {
			t.Errorf("%q changes nothing: %+v", bad, r)
		}
	}
}

// Typing at a program is asked about, with the program; asking after it, or
// stopping it, is not.
func TestKeysApproval(t *testing.T) {
	m := unifiedexec.NewManager()
	defer m.Close()
	dir := t.TempDir()
	o, err := m.ExecTTY(t.Context(), "cat", dir, 250*time.Millisecond)
	if err != nil {
		t.Skip(err) // no terminals here
	}
	piped, err := m.Exec(t.Context(), "sleep 60", dir, 250*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	turn := tools.Turn{Cwd: dir, Terminals: m}
	in := func(id int, chars string) string {
		b, _ := json.Marshal(map[string]any{"session_id": id, "chars": chars})
		return string(b)
	}
	r := needOf(t, tools.WriteStdin(), in(o.SessionID, "yes\r"), turn)
	if r.Need != approval.Must || r.Kind != approval.Keys || r.Text != "yes\r" || r.Into != "cat" || r.Dir != dir || r.Keys() != nil {
		t.Errorf("%+v", r)
	}
	for name, s := range map[string]string{"a poll": in(o.SessionID, ""), "an interrupt": in(o.SessionID, "\x03"),
		"no terminal": in(piped.SessionID, "yes\r"), "no such session": in(1, "yes\r")} {
		if r := needOf(t, tools.WriteStdin(), s, turn); r.Need != approval.Free {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// Only a user who is asked has the model say why.
func TestJustification(t *testing.T) {
	sh := usershell.Commands{User: usershell.Shell{Kind: usershell.Zsh, Path: "/bin/zsh"}}
	spec := tools.ExecCommand().Spec()
	if p := string(tools.Offer(spec, false, sh).Parameters); strings.Contains(p, "justification") {
		t.Errorf("nobody is asked: %s", p)
	}
	if p := string(tools.OfferAsked(spec, false, sh).Parameters); !strings.Contains(p, `"required":["cmd","justification"]`) || !json.Valid([]byte(p)) {
		t.Errorf("the user is asked: %s", p)
	}
}
