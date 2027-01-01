package kcodex_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 56's tests: which form of apply_patch a model gets, and a
// session with custom calls in it, sent, saved, resumed, rolled back.

// offered is the tool called name as p gives it to the model: in the
// tools field, or in the additional_tools item of Responses Lite.
func offered(t *testing.T, p model.Prompt, name string) codexapi.Tool {
	t.Helper()
	ts := p.Tools
	for _, it := range p.Input {
		if it.Type == "additional_tools" {
			ns, err := it.Namespaces()
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range ns {
				ts = append(ts, n.Tools...)
			}
		}
	}
	for _, tool := range ts {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("the model does not get %s: %+v", name, ts)
	return codexapi.Tool{}
}

const onePatch = "*** Begin Patch\n*** Update File: a.txt\n@@\n-one \"1\"\n+two <2>\n*** End Patch\n"

// TestApplyPatchForm: a model whose catalog entry says "freeform" gets
// apply_patch as a custom tool with Codex's grammar; one the catalog does
// not know, or one behind Chat Completions, gets the function. A call of
// either form changes the file.
func TestApplyPatchForm(t *testing.T) {
	js, err := json.Marshal(map[string]string{"input": onePatch})
	if err != nil {
		t.Fatal(err)
	}
	custom, fn := modeltest.CustomCall("call_1", "apply_patch", onePatch), modeltest.Call("call_1", "apply_patch", string(js))
	for _, tt := range []struct {
		name  string
		layer kcodextest.Layer
		model string
		want  string
		call  codexapi.Item
	}{
		{"catalog says freeform", kcodextest.Engine, "gpt-6.2-sol", "custom", custom},
		{"catalog says freeform, over HTTP", kcodextest.HTTP, "gpt-6.2-sol", "custom", custom},
		{"Responses Lite", kcodextest.HTTP, "gpt-6-luna", "custom", custom},
		{"calls the function all the same", kcodextest.HTTP, "gpt-6.2-sol", "custom", fn},
		{"not in the catalog", kcodextest.HTTP, "my-model", "function", fn},
		{"Chat Completions", kcodextest.Chat, "gpt-6.2-sol", "function", fn},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "a.txt")
			if err := os.WriteFile(file, []byte("one \"1\"\n"), 0o666); err != nil {
				t.Fatal(err)
			}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: tt.layer,
				Config: kcodex.Config{BypassApprovals: true, ModelName: tt.model, Cwd: dir, Tools: []kcodex.Tool{kcodex.ApplyPatch()}}},
				modeltest.Calls(tt.call), modeltest.Answer("改好了。"))
			if _, err := h.Run("把 one 改成 two"); err != nil {
				t.Fatal(err)
			}
			got := offered(t, h.Prompts()[0], "apply_patch")
			if got.Type != tt.want {
				t.Errorf("apply_patch is a %s tool, want %s", got.Type, tt.want)
			}
			if got.Type == "custom" && (got.Format == nil || got.Format.Syntax != "lark" ||
				!strings.Contains(got.Format.Definition, `begin_patch: "*** Begin Patch" LF`)) {
				t.Errorf("its format is %+v, want Codex's grammar", got.Format)
			}
			if got.Type == "function" && !strings.Contains(string(got.Parameters), `"input"`) {
				t.Errorf("its parameters are %s", got.Parameters)
			}
			in := h.Prompts()[1].Input
			last := in[len(in)-1]
			if last.Type != tt.call.Type+"_output" || !strings.HasPrefix(last.Output, "Success.") {
				t.Errorf("the model read %+v", last)
			}
			if data, _ := os.ReadFile(file); string(data) != "two <2>\n" {
				t.Errorf("a.txt is %q", data)
			}
		})
	}
}

// TestFreeformSaved: a session with a custom call, resumed from its file
// and then rolled back by one turn, still sends the call as it was, byte
// for byte.
func TestFreeformSaved(t *testing.T) {
	work, dir := t.TempDir(), filepath.Join(t.TempDir(), "sessions")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one \"1\"\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	cfg := kcodex.Config{BypassApprovals: true, ModelName: "gpt-6.2-sol", Cwd: work, SessionsDir: dir, Tools: []kcodex.Tool{kcodex.ApplyPatch()}}
	first := modeltest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "apply_patch", onePatch)), modeltest.Answer("改好了。"))
	cfg.Model = first
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	run(t, s, "把 one 改成 two")
	path := s.RolloutPath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	sent := first.Prompts()[1].Input // to the call and its result

	second := modeltest.New(t, modeltest.Answer("二。"), modeltest.Answer("改过的二。"))
	cfg.Model = second
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Open(path, rollout.LockDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if s, err = a.Resume(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	run(t, s, "第二轮")
	r, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	run(t, r, "改问第二轮")
	for i, p := range second.Prompts() {
		if !prefix(t, p.Input, sent) {
			t.Errorf("request %d after the resume does not start as the last one did:\n%q", i+1, said(p))
		}
	}
	if got := said(second.Prompts()[1]); got[len(got)-1] != "user 改问第二轮" {
		t.Errorf("the request after the rollback ends with %q", got)
	}
}

// TestFreeformSwitch: the model is switched in the middle of a session.
// Each request gives apply_patch the way its model takes it, and the
// calls already made stay what they were.
func TestFreeformSwitch(t *testing.T) {
	patchA := func(from, to string) string {
		return "*** Begin Patch\n*** Update File: a.txt\n@@\n-" + from + "\n+" + to + "\n*** End Patch"
	}
	js, err := json.Marshal(map[string]string{"input": patchA("two", "three")})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("one\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.HTTP,
		Config: kcodex.Config{BypassApprovals: true, ModelName: "gpt-6.2-sol", Cwd: dir, Tools: []kcodex.Tool{kcodex.ApplyPatch()}}},
		modeltest.Calls(modeltest.CustomCall("call_1", "apply_patch", patchA("one", "two"))), modeltest.Answer("二。"),
		modeltest.Calls(modeltest.Call("call_2", "apply_patch", string(js))), modeltest.Answer("三。"))
	if _, err := h.Run("改成 two"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value("my-model")}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Run("改成 three"); err != nil {
		t.Fatal(err)
	}
	ps := h.Prompts()
	for i, want := range []string{"custom", "custom", "function", "function"} {
		if got := offered(t, ps[i], "apply_patch").Type; got != want {
			t.Errorf("request %d gives apply_patch as a %s tool, want %s", i+1, got, want)
		}
	}
	var kinds []string
	for _, it := range ps[3].Input {
		if it.IsToolCall() || it.IsToolOutput() {
			kinds = append(kinds, it.Type)
		}
	}
	if got, want := strings.Join(kinds, " "), "custom_tool_call custom_tool_call_output function_call function_call_output"; got != want {
		t.Errorf("the calls in the last request: %s\nwant: %s", got, want)
	}
	if data, _ := os.ReadFile(file); string(data) != "three\n" {
		t.Errorf("a.txt is %q", data)
	}
}
