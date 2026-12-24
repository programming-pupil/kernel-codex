package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

const pixel = "data:image/png;base64,AAAA" // nobody here looks inside

// draw returns a picture, fails, or panics, as its argument says.
func draw() tools.Tool {
	spec := codexapi.FunctionTool("draw", "Draw.",
		json.RawMessage(`{"type":"object","properties":{"what":{"type":"string","description":"What."}},"required":["what"],"additionalProperties":false}`))
	return tools.NewParts(spec, func(_ context.Context, args struct{ What string }) (codexapi.Result, error) {
		switch args.What {
		case "nothing":
			return codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(pixel)}}, errors.New("nothing to draw")
		case "panic":
			panic("no ink")
		}
		return codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(pixel), codexapi.TextPart(args.What)}}, nil
	})
}

// TestRunOutput: a PartsTool's result comes back whole, whatever wraps
// the tool; its failures are text, as any tool's; and RunCall and Run,
// which give text only, say where the picture was, not what is in it.
// Lesson 59.
func TestRunOutput(t *testing.T) {
	for name, tool := range map[string]tools.Tool{
		"plain": draw(), "parallel": tools.Parallel(draw()), "both": tools.FinishOnCancel(tools.Parallel(draw())),
	} {
		t.Run(name, func(t *testing.T) {
			r := tools.MustRegistry(tool)
			call := modeltest.Call("call_1", "draw", `{"what":"a cat"}`)
			want := codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(pixel), codexapi.TextPart("a cat")}}
			if out, ok := r.RunOutput(t.Context(), call); !ok || !reflect.DeepEqual(out, want) {
				t.Errorf("%v %+v", ok, out)
			}
			if out, ok := r.RunCall(t.Context(), call); !ok || out != "[image]\na cat" {
				t.Errorf("RunCall: %v %q", ok, out)
			}
			for args, says := range map[string]string{
				`{"what":"nothing"}`: "error: nothing to draw",
				`{"what":"panic"}`:   "error: draw panicked: no ink",
				`{"what":7}`:         "error: the arguments do not fit the schema of draw:\n",
				`{"what":`:           "error: arguments are not valid JSON: ",
			} {
				out, ok := r.RunOutput(t.Context(), modeltest.Call("call_2", "draw", args))
				if ok || out.Parts != nil || !strings.HasPrefix(out.Text, says) {
					t.Errorf("%s: %v %+v, want %q", args, ok, out, says)
				}
			}
		})
	}
}

// TestRunOutputInNamespace: a PartsTool in a namespace, and a tool that
// gives text beside it.
func TestRunOutputInNamespace(t *testing.T) {
	ts := tools.Namespaced("art", "Pictures.", draw())
	r := tools.MustRegistry(append(ts, tools.UpdatePlan())...)
	call := modeltest.Call("call_1", "draw", `{"what":"a cat"}`)
	call.Namespace = "art"
	if out, ok := r.RunOutput(t.Context(), call); !ok || !out.HasImage() {
		t.Errorf("%v %+v", ok, out)
	}
	out, ok := r.RunOutput(t.Context(), modeltest.Call("call_2", "update_plan", `{"plan":[]}`))
	if !ok || out.Text != "Plan updated" || out.Parts != nil {
		t.Errorf("%v %+v", ok, out)
	}
}
