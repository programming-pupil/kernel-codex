package kcodex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 86: a model that has exec alone is told which of the tools in it
// changed.

var (
	inPieces = map[string]bool{"incremental_exec_tools": true}
	asWhole  = map[string]bool{"incremental_exec_tools": false}
)

// inTill is a program whose tools are till's, for a model that has exec alone.
// clock.sleep, which no script can call, is beside it: apitest takes an item with
// exec and nothing else for tools at the head of the request.
func inTill(features map[string]bool) func(*kcodextest.Options) {
	return func(o *kcodextest.Options) {
		o.Config.ModelName, o.Config.Tools, o.Config.Features = "gpt-6-luna", []kcodex.Tool{kcodex.CodeMode(), kcodex.Sleep()}, features
	}
}

var inExec = regexp.MustCompile(`(?m)^(?:tools\.([\w$]+)\(|// ## (\w+))`)

// toldExec is what p's input says of the tools in exec, in the order it does:
// "exec" and all it tells of, "but" and what is another now, "no" and what is
// gone; and as toldTools, of the tools the model has itself.
func toldExec(t *testing.T, p model.Prompt) []string {
	t.Helper()
	var out []string
	for i, it := range p.Input {
		one := p
		one.Input = p.Input[i : i+1]
		says, text := "", ""
		if it.Type == "additional_tools" {
			if names := toldTools(t, one); !strings.HasPrefix(names[0], "exec") {
				out = append(out, names...)
				continue
			}
			says, text = "exec", execOf(t, nil, one.Input).Description
		} else {
			for body := range fragment.Said(one.Input, fragment.ExecTools) {
				says, text = "but", body
			}
			for body := range fragment.Said(one.Input, fragment.RemovedExecTools) {
				says = "no"
				for l := range strings.Lines(body) {
					if name, ok := strings.CutPrefix(l, "- tools."); ok {
						says += " " + strings.TrimSpace(name)
					}
				}
			}
		}
		if says == "" {
			out = append(out, toldTools(t, one)...)
			continue
		}
		for _, m := range inExec.FindAllStringSubmatch(text, -1) {
			if says += " " + m[1]; m[2] != "" {
				says += "#" + m[2]
			}
		}
		out = append(out, says)
	}
	return out
}

func wantExec(t *testing.T, when string, p model.Prompt, want ...string) {
	t.Helper()
	if got := toldExec(t, p); !slices.Equal(got, want) {
		t.Errorf("%s: it reads of\n  %s\nwant\n  %s", when, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// goesOn fails the test if one of ps does not begin with all that the one before
// it was, as it is sent.
func goesOn(t *testing.T, ps []model.Prompt) {
	t.Helper()
	sent := func(items []codexapi.Item) []byte {
		b, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for i := 1; i < len(ps); i++ {
		if a, b := ps[i-1].Input, ps[i].Input; len(a) > len(b) || !bytes.Equal(sent(a), sent(b[:len(a)])) {
			t.Errorf("request %d does not begin as request %d was", i+1, i)
		}
	}
}

const tillInExec = "exec #till till__refund till__list_refunds"

// TestExecTold, at both layers: a script of the model's runs as the program puts
// one tool in the place of another. The next request says so, at its end; the
// script after it can call the tool it was told of, and not the one it was told
// is gone. So what the model is told and what a script finds change in one step.
func TestExecTold(t *testing.T) {
	for _, l := range kcodextest.Layers {
		for name, tt := range map[string]struct {
			features map[string]bool
			want     []string
		}{
			"in pieces": {inPieces, []string{tillInExec, "but #till till__request_refund", "no till__refund"}},
			"as whole":  {asWhole, []string{tillInExec, "exec #till till__request_refund till__list_refunds"}},
		} {
			var h *kcodextest.Harness
			var ran []string
			run := func(ctx context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
				if ran = append(ran, c.Name); len(ran) == 1 {
					return kcodex.ToolResult{Text: "ok"}, h.Session.ReplaceDynamicTools(ctx, []kcodex.DynamicTool{stillOpen()})
				}
				return kcodex.ToolResult{Text: "ok"}, nil
			}
			h = kcodextest.NewWith(t, atTill(run, func(o *kcodextest.Options) {
				inTill(tt.features)(o)
				o.Layer = l
			}),
				modeltest.Calls(scriptCall("gpt-6-luna", "c1", `await tools.till__refund({order_id: 'O-1'}); text(Object.keys(tools))`)),
				modeltest.Calls(scriptCall("gpt-6-luna", "c2", `text(await tools.till__request_refund({order_id: 'O-1'})); text(Object.keys(tools)); await tools.till__refund({order_id: 'O-1'})`)),
				modeltest.Answer("交上去了。"))
			if _, err := h.Run("O-1 退款"); err != nil {
				t.Fatal(err)
			}
			ps := h.Prompts()
			goesOn(t, ps)
			for i, n := range []int{1, len(tt.want), len(tt.want)} {
				wantExec(t, l.String()+", "+name, ps[i], tt.want[:n]...)
			}
			if out := ps[1].Input[3].Output; !strings.HasSuffix(out, "\nOutput:\n[\"till__refund\",\"till__list_refunds\"]") {
				t.Errorf("%s, %s: the script that ran then finds %q", l, name, out)
			}
			if out := lastOutput(h); !strings.Contains(out, "\nOutput:\nok\n[\"till__request_refund\",\"till__list_refunds\"]\nScript error:") ||
				!strings.Contains(out, "\nThere is no tools.till__refund. Like it: ") || !strings.Contains(out, "tools.till__request_refund.\n") {
				t.Errorf("%s, %s: the script after it finds %q", l, name, out)
			}
			if !slices.Equal(ran, []string{"refund", "request_refund"}) {
				t.Errorf("%s, %s: ran %q", l, name, ran)
			}
		}
	}
}

// TestExecTakenBack: a turn that is dropped takes with it what the model was told
// in it; a session that forks off keeps that, and one that is resumed.
func TestExecTakenBack(t *testing.T) {
	eachStore(t, func(t *testing.T, st threadstore.Store) {
		m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"), modeltest.Answer("五。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: st, RunDynamicTool: ranIt,
			Tools: []kcodex.Tool{kcodex.CodeMode()}, Features: inPieces})
		if err != nil {
			t.Fatal(err)
		}
		s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
		if err != nil {
			t.Fatal(err)
		}
		next := func(to *kcodex.Session, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = to.Close() })
			s = to
		}
		say(t, s, "在吗")
		replaceTools(t, s, stillOpen())
		say(t, s, "O-1 退款")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		next(a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}))
		replaceTools(t, s, closed())
		say(t, s, "O-2 退款") // the turn that told of request_refund is no more: it is told again
		next(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{SameCache: true}))
		replaceTools(t, s, till())
		say(t, s, "O-3 退款")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		next(a.ResumeID(t.Context(), s.ID()))
		say(t, s, "O-4 退款")
		ps := m.Prompts()
		other := []string{tillInExec, "but #till till__request_refund", "no till__refund"}
		wantExec(t, "before", ps[1], other...)
		back := append(other, "but #till till__refund", "no till__request_refund")
		wantExec(t, "taken back", ps[2], other...)
		wantExec(t, "forked", ps[3], back...)
		wantExec(t, "resumed", ps[4], back...)
		goesOn(t, ps[2:])
		goesOn(t, []model.Prompt{ps[0], ps[2]})
	})
}

// TestExecSuspended: a turn that was suspended goes on in a process whose program
// has other tools.
func TestExecSuspended(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("读完了。").Hold(0, g), modeltest.Answer("读完了。"))
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: threadstore.NewMemory(nil), Features: inPieces,
		Tools: []kcodex.Tool{kcodex.CodeMode(), kcodex.UpdatePlan()}}
	suspended(t, cfg, g, func(c *kcodex.Config) { c.Tools = []kcodex.Tool{kcodex.CodeMode(), kcodex.CurrTime()} }, kcodex.Input{kcodex.InputText("把图纸读一遍")})
	wantExec(t, "going on", m.Prompts()[1], "exec update_plan", "but #clock clock__curr_time", "no update_plan")
}

// TestExecSettings: a session that goes on with the setting the other way, or
// whose model gets the tools themselves for a while. It says nothing if nothing
// changed, whatever the setting was then; what changed it says as the setting is
// now. The tools it had itself and finds in exec are not told to be gone: it may
// call them either way.
func TestExecSettings(t *testing.T) {
	byItself := modeltest.Call("c1", "refund", `{"order_id":"O-7"}`)
	byItself.Namespace = "till"
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"), modeltest.Answer("五。"), modeltest.Answer("六。"),
		modeltest.Calls(byItself, scriptCall("gpt-6-luna", "c2", `text(await tools.till__refund({order_id: 'O-7'}))`)), modeltest.Answer("七。"), modeltest.Answer("八。"))
	st := threadstore.NewMemory(nil)
	var id string
	next := func(words, mode string, features map[string]bool, ts ...kcodex.DynamicTool) {
		t.Helper()
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: st, RunDynamicTool: ranIt, ToolMode: mode,
			Tools: []kcodex.Tool{kcodex.CodeMode()}, Features: features})
		if err != nil {
			t.Fatal(err)
		}
		s := (*kcodex.Session)(nil)
		if id == "" {
			s, err = a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: ts})
		} else {
			s, err = a.ResumeID(t.Context(), id)
		}
		if err != nil {
			t.Fatal(err)
		}
		id = s.ID()
		if len(ts) > 0 {
			replaceTools(t, s, ts...)
		}
		say(t, s, words)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	const only, direct = kcodex.ToolModeCodeModeOnly, kcodex.ToolModeDirect
	next("一", only, asWhole, till()) // as a session of before this lesson
	next("二", only, inPieces)
	next("三", only, inPieces, stillOpen())
	next("四", only, asWhole)
	next("五", only, asWhole, till())
	next("六", direct, inPieces)
	next("七", only, inPieces)
	pays := till()
	pays.Tools = pays.Tools[:1]
	next("八", only, inPieces, pays)
	ps := m.Prompts()
	if in := ps[7].Input; in[len(in)-2].Output != "ran till.refund" || !strings.HasSuffix(in[len(in)-1].Output, "\nOutput:\nran till.refund") {
		t.Errorf("called by the model itself, and in a script: %q, %q", in[len(in)-2].Output, in[len(in)-1].Output)
	}
	ps = slices.Delete(ps, 7, 8)
	want := []string{tillInExec, "but #till till__request_refund", "no till__refund", tillInExec,
		"till.refund till.list_refunds", "no functions.exec", tillInExec, "no till__list_refunds", "no till.list_refunds"}
	for i, n := range []int{1, 1, 3, 3, 4, 6, 7, 9} {
		wantExec(t, fmt.Sprintf("turn %d", i+1), ps[i], want[:n]...)
	}
	goesOn(t, ps)
}

// TestExecSwitched: on a model that has its tools elsewhere the conversation says
// nothing of the pieces; what changes there the other is told once it is back.
func TestExecSwitched(t *testing.T) {
	h := kcodextest.NewWith(t, atTill(ranIt, inTill(inPieces)), modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	turn := func(model, words string) {
		t.Helper()
		if _, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: &model}); err != nil {
			t.Fatal(err)
		}
		say(t, h.Session, words)
	}
	turn("gpt-6-luna", "一")
	replaceTools(t, h.Session, stillOpen())
	turn("gpt-6-luna", "二")
	replaceTools(t, h.Session, closed())
	turn("gpt-5.5", "三")
	turn("gpt-6-luna", "四")
	ps := h.Prompts()
	if got := toldExec(t, ps[2]); got != nil || ps[2].Declared {
		t.Errorf("gpt-5.5 reads of %q", got)
	}
	wantExec(t, "back", ps[3], tillInExec, "but #till till__request_refund", "no till__refund", "but #till")
	goesOn(t, []model.Prompt{ps[0], ps[1], ps[3]})
}

// warmer is a fake model that can get ready ahead, and notes what it read then.
type warmer struct {
	*modeltest.Model
	warmed chan model.Prompt
}

func (w warmer) Prewarm(_ context.Context, p model.Prompt) (*model.Warmed, error) {
	w.warmed <- p
	return &model.Warmed{}, nil
}

// TestExecPrewarmed: with other tools in, the model gets ready with the same piece
// that the turn after it tells. Were that exec anew, what was got ready would be of
// no use.
func TestExecPrewarmed(t *testing.T) {
	m := warmer{modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。")), make(chan model.Prompt, 9)}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", RunDynamicTool: ranIt, Tools: []kcodex.Tool{kcodex.CodeMode()}, Features: inPieces, Prewarm: true})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	replaceTools(t, s, stillOpen())
	if err := s.Prewarm(t.Context()); err != nil {
		t.Fatal(err)
	}
	say(t, s, "二")
	if len(m.warmed) != 2 {
		t.Fatalf("it got ready %d times", len(m.warmed))
	}
	for i, want := range [][]string{{tillInExec}, {tillInExec, "but #till till__request_refund", "no till__refund"}} {
		warm, asked := <-m.warmed, m.Prompts()[i]
		wantExec(t, "getting ready", warm, want...)
		if goesOn(t, []model.Prompt{warm, asked}); len(asked.Input) != len(warm.Input)+1 {
			t.Errorf("%d items were got ready, and %d asked", len(warm.Input), len(asked.Input))
		}
	}
}
