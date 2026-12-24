package kcodex_test

import (
	"context"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 70: a script that calls the session's tools.

// execOf is exec as p describes it to the model, in the tools field or in
// Responses Lite's item.
func execOf(t *testing.T, ts []codexapi.Tool, input []codexapi.Item) codexapi.Tool {
	t.Helper()
	for _, it := range input {
		if it.Type == "additional_tools" {
			ns, err := it.Namespaces()
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range ns {
				ts = append(slices.Clip(ts), n.Tools...)
			}
		}
	}
	i := slices.IndexFunc(ts, func(t codexapi.Tool) bool { return t.Name == "exec" })
	if i < 0 {
		t.Fatalf("no exec among %d tools", len(ts))
	}
	return ts[i]
}

// TestCodeModeTurn: a script calls a tool of every request, and two the
// model would have to look for. The caller hears of each call, under the
// script's; the history has the script and what it showed, and so do the
// session's file and the session that goes on from it.
func TestCodeModeTurn(t *testing.T) {
	const script = `
		const [a, b] = await Promise.all([tools.billing__get_invoice({order_id: "O-1"}), tools.parcels__track({order_id: "O-1"})]);
		await tools.note({});
		text(a + ", " + b);`
	for _, l := range kcodextest.Layers {
		for _, tc := range []struct {
			model, kind string
			call        codexapi.Item
		}{
			{"gpt-5.5", "custom", modeltest.CustomCall("call_1", "exec", script)},
			{"gpt-6-luna", "custom", modeltest.CustomCall("call_1", "exec", script)},
			{"fake", "function", modeltest.Call("call_1", "exec", `{"code":`+quoted(script)+`}`)},
		} {
			t.Run(l.String()+" "+tc.model, func(t *testing.T) {
				s := &shop{}
				dir := t.TempDir()
				o := kcodextest.Options{Layer: l, Config: kcodex.Config{ModelName: tc.model, Tools: append(s.tools(), kcodex.CodeMode()),
					ToolSearchFrom: 1, ToolMode: kcodex.ToolModeCodeMode, SessionsDir: dir}}
				h := kcodextest.NewWith(t, o, modeltest.Calls(tc.call), modeltest.Answer("查好了。"))
				if _, err := h.Run("O-1 的发票和包裹"); err != nil {
					t.Fatal(err)
				}
				if want := []string{"get_invoice", "track", "note"}; !slices.Equal(s.ran, want) {
					t.Errorf("ran %q, want %q", s.ran, want)
				}
				if out := lastOutput(h); !strings.HasPrefix(out, "Script completed\nWall time ") || !strings.HasSuffix(out, " seconds\nOutput:\nget_invoice: ok, track: ok") {
					t.Errorf("the model reads %q", out)
				}
				ps := h.Prompts()
				if got, want := len(ps[1].Input)-len(ps[0].Input), 2; got != want {
					t.Errorf("the history has %d items more, want %d: the call, and its result", got, want)
				}
				exec := execOf(t, ps[0].Tools, ps[0].Input)
				later := "\n- the tools tool_search finds, too: "
				if tc.model == "fake" { // it knows no tool_search: all of them are there
					later = "\n- tools.billing__create_refund(args): string\n"
				}
				if exec.Type != tc.kind || !strings.Contains(exec.Description, "\n- tools.note(args): string"+later) {
					t.Errorf("exec is a %s:\n%s", exec.Type, exec.Description)
				}
				for _, want := range []string{"tool exec started (call_1)", "tool call_1 > billing.get_invoice started (call_1-1)",
					"tool call_1 > parcels.track done (call_1-2): track: ok", "tool call_1 > note done (call_1-3): note: ok"} {
					if !strings.Contains(h.Timeline(), want) {
						t.Errorf("the events do not say %q:\n%s", want, h.Timeline())
					}
				}

				if err := h.Session.Close(); err != nil {
					t.Fatal(err)
				}
				files, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*", "*.jsonl"))
				if len(files) != 1 {
					t.Fatalf("session files: %q", files)
				}
				b, err := os.ReadFile(files[0])
				if err != nil || strings.Contains(string(b), "call_1-") || !strings.Contains(string(b), "Script completed") {
					t.Errorf("the session's file: %v\n%s", err, b)
				}
				saved, err := rollout.Open(files[0], rollout.LockDir(dir))
				if err != nil {
					t.Fatal(err)
				}
				o.Resume = saved
				h = kcodextest.NewWith(t, o, modeltest.Answer("是。"))
				if _, err := h.Run("都好了？"); err != nil {
					t.Fatal(err)
				}
				if out := lastOutput(h); !strings.HasSuffix(out, "get_invoice: ok, track: ok") {
					t.Errorf("resumed, the model reads %q", out)
				}
			})
		}
	}
}

func quoted(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestCodeModeHostTools: a script calls the host's own tools, which hears
// under which id; and after the host has put others in their place, the
// next script finds those.
func TestCodeModeHostTools(t *testing.T) {
	var ids []string
	run := func(_ context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		ids = append(ids, c.CallID+" "+c.String())
		return kcodex.ToolResult{Text: "R-7001"}, nil
	}
	for _, l := range kcodextest.Layers {
		ids = nil
		h := kcodextest.NewWith(t, atTill(run, func(o *kcodextest.Options) {
			o.Layer = l
			o.Config.Tools = append(o.Config.Tools, kcodex.CodeMode())
		}),
			modeltest.Calls(modeltest.Call("c1", "exec", `{"code":"for (const id of ['O-1', 'O-2']) text(await tools.till__refund({order_id: id}))"}`)), modeltest.Answer("退了。"),
			modeltest.Calls(modeltest.Call("c2", "exec", `{"code":"text(Object.keys(tools)); return await tools.count({order_id: 'O-3'})"}`)), modeltest.Answer("一单。"))
		if _, err := h.Run("O-1、O-2 退款"); err != nil {
			t.Fatal(err)
		}
		if out := lastOutput(h); !strings.HasSuffix(out, "\nOutput:\nR-7001\nR-7001") {
			t.Errorf("%s: the model reads %q", l, out)
		}
		if err := h.Session.ReplaceDynamicTools(t.Context(), []kcodex.DynamicTool{kcodex.DynamicFunction("count", "", orderSchema)}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Run("数一数"); err != nil {
			t.Fatal(err)
		}
		if out := lastOutput(h); !strings.HasSuffix(out, "\nOutput:\n[\"update_plan\",\"count\"]\nR-7001") {
			t.Errorf("%s: the model reads %q", l, out)
		}
		if want := []string{"c1-1 till.refund", "c1-2 till.refund", "c2-1 count"}; !slices.Equal(ids, want) {
			t.Errorf("%s: the program ran %q, want %q", l, ids, want)
		}
	}
}

// TestCodeModeToolsReplaced: the host puts other tools in place while a
// script runs. That script still has the names it began with, and its next
// call is not run; a script later in the same turn finds the new ones.
func TestCodeModeToolsReplaced(t *testing.T) {
	var h *kcodextest.Harness
	var ran []string
	run := func(ctx context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		if ran = append(ran, c.String()); len(ran) == 1 {
			if err := h.Session.ReplaceDynamicTools(ctx, []kcodex.DynamicTool{kcodex.DynamicFunction("count", "", orderSchema)}); err != nil {
				return kcodex.ToolResult{}, err
			}
		}
		return kcodex.ToolResult{Text: "R-7001"}, nil
	}
	h = kcodextest.NewWith(t, atTill(run, func(o *kcodextest.Options) { o.Config.Tools = []kcodex.Tool{kcodex.CodeMode()} }),
		modeltest.Calls(modeltest.Call("c1", "exec", `{"code":"for (const id of ['O-1', 'O-2']) text(await tools.till__refund({order_id: id}))"}`)),
		modeltest.Calls(modeltest.Call("c2", "exec", `{"code":"text(Object.keys(tools)); return await tools.count({order_id: 'O-3'})"}`)), modeltest.Answer("一单。"))
	if _, err := h.Run("O-1、O-2 退款"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"till.refund", "count"}; !slices.Equal(ran, want) {
		t.Errorf("the program ran %q, want %q", ran, want)
	}
	input := h.Prompts()[1].Input
	if out := input[len(input)-1].Output; !strings.HasPrefix(out, "Script failed\n") || !strings.Contains(out, "\nR-7001\nScript error:\nError: till__refund: ") {
		t.Errorf("of the first script, the model reads %q", out)
	}
	if out := lastOutput(h); !strings.HasSuffix(out, "\nOutput:\n[\"count\"]\nR-7001") {
		t.Errorf("of the second, %q", out)
	}
}

// TestCodeModeDraws: a script has two pictures made, and shows one. Both
// are saved, each under its call's id; the model sees the one.
func TestCodeModeDraws(t *testing.T) {
	dir := t.TempDir()
	white, blue := apitest.Picture(64, 40, color.White), apitest.Picture(64, 40, color.RGBA{B: 200, A: 255})
	api := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", `
		await tools.image_gen__imagegen({prompt: "a white mug"});
		const cup = await tools.image_gen__imagegen({prompt: "a blue mug"});
		image(cup); text(cup.text);`)), modeltest.Answer("画好了。"))
	api.ServeImages(func(n int, _ codexapi.ImageRequest) apitest.ImageReply {
		return apitest.ImageReply{Image: [][]byte{white, blue}[n-1]}
	})
	a, err := kcodex.New(kcodex.Config{BaseURL: api.URL(), APIKey: "test", ModelName: "gpt-6-luna",
		Drawer:   &codexapi.Client{BaseURL: api.URL(), APIKey: "test"},
		Tools:    []kcodex.Tool{kcodex.ImageGen(nil), kcodex.CodeMode()},
		ImageGen: kcodex.ImageGenConfig{Dir: dir, Quality: "low"}})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer func() { _ = s.Close() }()
	var result codexapi.Result
	if _, err := s.Run(t.Context(), "画两只杯子，蓝的给我看", func(ev kcodex.Event) {
		if sent, ok := ev.(kcodex.RequestSent); ok && sent.N == 2 {
			result = sent.Input[len(sent.Input)-1].Result()
		}
	}); err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]byte{white, blue} {
		name := filepath.Join(dir, s.ID(), "call_1-"+string(rune('1'+i))+".png")
		if got, err := os.ReadFile(name); err != nil || !slices.Equal(got, want) {
			t.Errorf("picture %d: %v", i+1, err)
		}
	}
	if len(result.Parts) != 3 || result.Parts[1].Type != "input_image" || !strings.HasPrefix(result.Parts[2].Text, "Saved to ") {
		t.Errorf("the model reads %.300s", result)
	}
}

// TestCodeModeStopped: the user stops a turn whose script waits for a call.
// The turn ends at once, the script's call last of all, and the next
// request says how far the script got.
func TestCodeModeStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wait := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "wait_for", Parameters: json.RawMessage(`{"type":"object","properties":{"minutes":{"type":"integer"}}}`)},
			func(ctx context.Context, a struct{ Minutes int }) (string, error) {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(time.Duration(a.Minutes) * time.Minute):
					return "waited", nil
				}
			})
		m := modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "exec", `{"code":"text(await tools.wait_for({minutes: 1})); await tools.wait_for({minutes: 60})"}`)),
			modeltest.Answer("停了。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: []kcodex.Tool{wait, kcodex.CodeMode()}})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		start := time.Now()
		var last kcodex.ToolDone
		if _, err := s.Run(ctx, "等一等", func(ev kcodex.Event) {
			if d, ok := ev.(kcodex.ToolDone); ok {
				last = d
			}
		}); err == nil || time.Since(start) != 10*time.Minute {
			t.Errorf("the turn ended after %v: %v", time.Since(start), err)
		}
		if last.Call.CallID != "call_1" || last.Aborted {
			t.Errorf("the last to end is %s", last.Call.CallID)
		}
		if _, err := s.Run(t.Context(), "到哪了？", nil); err != nil {
			t.Fatal(err)
		}
		var got string
		for _, it := range m.Prompts()[1].Input {
			if it.IsToolOutput() {
				got = it.Output
			}
		}
		if !strings.HasPrefix(got, "Script aborted by user\nWall time 600.0 seconds\nOutput:\nwaited\nCalls it had made, which are not undone: wait_for ×2 (1 failed)\nCalls still running then:\n- wait_for failed: ") {
			t.Errorf("the model reads\n%s", got)
		}
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
}
