//go:build unix

package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// scripted runs a turn whose model writes script for exec, with the tools
// ts besides, and returns what the model reads of it, and whether it is a
// success. later are tools it has to look for.
func scripted(t *testing.T, ctx context.Context, turn tools.Turn, script string, ts []tools.Tool, later ...codexapi.Tool) (codexapi.Result, bool) {
	t.Helper()
	reg := tools.MustRegistry(append(slices.Clip(ts), tools.CodeMode())...)
	turn.Scriptable, turn.Deferred, turn.Nested = reg.Specs(), later, engine.Nested
	call := codexapi.Item{Type: "custom_tool_call", CallID: "call_1", Name: "exec", Input: script}
	replies := []modeltest.Reply{modeltest.Calls(call)}
	if _, stopped := ctx.Deadline(); !stopped {
		replies = append(replies, modeltest.Answer("好了。"))
	}
	var got codexapi.Result
	var success bool
	var h history.History
	_, err := engine.RunTurn(tools.WithTurn(ctx, turn), engine.Config{
		Model: modeltest.New(t, replies...), ModelName: "fake",
		Tools: reg.Specs(), RunOutput: reg.RunOutput, Parallel: reg.Parallel, FinishesOnCancel: reg.FinishesOnCancel,
		Notify: func(ev engine.Event) {
			if d, ok := ev.(engine.ToolDone); ok && d.Parent == "" {
				got, success = codexapi.Result{Text: d.Output, Parts: d.Parts}, *d.Success
			}
		},
	}, &h, "一次做完")
	if err != nil && ctx.Err() == nil {
		t.Fatal(err)
	}
	return got, success
}

// orders are three tools: get_order gives an order as JSON, and says so;
// add_note says a sentence; ask_price takes a line of text.
func orders() []tools.Tool {
	get := codexapi.FunctionTool("get-order", "Get an order.", json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`))
	get.OutputSchema = json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"},"total":{"type":"number"}},"required":["id","total"]}`)
	note := codexapi.FunctionTool("add_note", "Add a note.", json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}`))
	return []tools.Tool{
		tools.Parallel(tools.New(get, func(_ context.Context, a struct{ ID int }) (string, error) {
			if a.ID > 100 {
				return "", fmt.Errorf("no order %d", a.ID)
			}
			return fmt.Sprintf(`{"id":%d,"total":%d}`, a.ID, a.ID*10), nil
		})),
		tools.New(note, func(_ context.Context, a struct{ Text string }) (string, error) { return "noted: " + a.Text, nil }),
		tools.Freeform(codexapi.CustomTool("ask_price", "Ask for a price.", nil),
			func(_ context.Context, input string) (string, error) { return "price of " + input, nil }),
	}
}

var tookTime = regexp.MustCompile(`Wall time \d+\.\d seconds`)

func reads(t *testing.T, r codexapi.Result, want string) {
	t.Helper()
	if got := tookTime.ReplaceAllString(r.String(), "Wall time T"); got != want {
		t.Errorf("the model reads\n%s\nwant\n%s", got, want)
	}
}

const completed, failed = "Script completed\nWall time T\nOutput:\n", "Script failed\nWall time T\nOutput:\n"

// TestCodeMode: a script calls a function with JSON for an answer, one with
// a sentence, and a custom tool, and the model reads what it shows of them.
func TestCodeMode(t *testing.T) {
	out, ok := scripted(t, t.Context(), tools.Turn{}, `
		const all = await Promise.all([1, 2, 3].map(id => tools.get_order({id})));
		text(all.reduce((sum, o) => sum + o.total, 0));
		text(await tools.add_note({text: "三单"}));
		text(await tools.ask_price("tea"));
		return {ids: all.map(o => o.id)};`, orders())
	if !ok {
		t.Error("it failed")
	}
	reads(t, out, completed+"60\nnoted: 三单\nprice of tea\n{\"ids\":[1,2,3]}")
}

// TestCodeModeTold: what the model reads when not all is well.
func TestCodeModeTold(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
		ok                 bool
	}{
		{"nothing shown", `await tools.get_order({id: 1});`,
			completed + "(The script showed nothing: text(value) shows you a value.)", true},
		{"a call that failed, caught", `try { await tools.get_order({id: 404}) } catch (e) { text("skipped, " + e.message) }`,
			completed + "skipped, get_order: no order 404\n1 of its 1 calls failed, and the script went on without. The first: get_order: no order 404", true},
		{"and nothing said of it", `let sum = 0; for (const id of [1, 404, 2, 405]) try { sum += (await tools.get_order({id})).total } catch {} text(sum)`,
			completed + "30\n2 of its 4 calls failed, and the script went on without. The first: get_order: no order 404", true},
		{"and not caught", "text('before');\nawait tools.add_note({text: 'x'});\nfor (const id of [1, 2, 404]) await tools.get_order({id});", failed +
			"before\nScript error:\nError: get_order: no order 404\n    at line 3, column 52\n" +
			"Calls it had made, which are not undone: add_note, get_order ×3 (1 failed)", false},
		{"wrong arguments", `await tools.get_order({id: "one"})`, failed +
			"Script error:\nError: get_order: the arguments do not fit the schema of get-order:\n/id: want integer, got string\n    at line 1, column 22\n" +
			"Calls it had made, which are not undone: get_order (1 failed)", false},
		{"not JavaScript", "text('a');\nlet x = ;", failed + "Script error:\nSyntaxError: Unexpected token ;\n    at line 2, column 9", false},
		{"not awaited", `tools.add_note({text: "x"}); text("done")`, completed +
			"done\nThe script ended without waiting for these calls (await them); they ran to their end:\n- add_note: noted: x", true},
		{"not awaited, and failed", `tools.get_order({id: 404}); text("done")`, completed +
			"done\nThe script ended without waiting for these calls (await them); they ran to their end:\n- get_order failed: no order 404", true},
		{"an error nobody looked at", `(async () => { throw new Error("lost") })(); text("done")`, completed +
			"done\nErrors the script did not look at:\n- Error: lost\n    at line 1, column 22\n    at line 1, column 42", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, ok := scripted(t, t.Context(), tools.Turn{}, tc.script, orders())
			if ok != tc.ok {
				t.Errorf("success is %v", ok)
			}
			reads(t, out, tc.want)
		})
	}
}

// TestCodeModeCommands: a command's answer is data to a script, whole; what
// it shows of it is cut to what the model keeps of a tool's output.
func TestCodeModeCommands(t *testing.T) {
	m := unifiedexec.NewManager()
	t.Cleanup(m.Close)
	turn := tools.Turn{Cwd: t.TempDir(), Terminals: m, Truncation: models.TruncationPolicy{Mode: models.Bytes, Limit: 60}}
	out, ok := scripted(t, t.Context(), turn, `
		const r = await tools.exec_command({cmd: "seq 1 5000; exit 3"});
		text([r.exit_code, r.output.length, typeof r.wall_time_seconds, r.session_id === undefined, r.output.trim().split("\n").length]);
		const cut = await tools.exec_command({cmd: "seq 1 5000", max_output_tokens: 5});
		text(cut.output.includes("tokens truncated"));
		const on = await tools.exec_command({cmd: "read x; echo got $x", tty: true, yield_time_ms: 250});
		const end = await tools.write_stdin({session_id: on.session_id, chars: "tea\n"});
		text([on.exit_code === undefined, end.exit_code, end.output.includes("got tea")]);`, []tools.Tool{tools.ExecCommand(), tools.WriteStdin()})
	if !ok {
		t.Error("it failed")
	}
	reads(t, out, completed+"[3,23893,\"number\",true,5000]\ntrue\n[true,0,true]")

	out, _ = scripted(t, t.Context(), turn, `text((await tools.exec_command({cmd: "seq 1 5000"})).output)`, []tools.Tool{tools.ExecCommand()})
	reads(t, out, completed+"1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n…23833 chars truncated…4995\n4996\n4997\n4998\n4999\n5000\n")
}

// TestCodeModePictures: a script gets a picture as a data URL it can hand
// on, and the model sees what it was shown, in order.
func TestCodeModePictures(t *testing.T) {
	dir := t.TempDir()
	png := encoded(t, asPNG)
	if err := os.WriteFile(filepath.Join(dir, "a.png"), png, 0o600); err != nil {
		t.Fatal(err)
	}
	url := images.FileURL(png)
	two := tools.NewParts(codexapi.FunctionTool("two", "Two pictures.", json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)),
		func(context.Context, struct{}) (codexapi.Result, error) {
			p := codexapi.ImagePart(url)
			return codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("both"), p, p}}, nil
		})
	turn := tools.Turn{Cwd: dir, Images: images.High}
	out, ok := scripted(t, t.Context(), turn, `
		const one = await tools.view_image({path: "a.png"});
		text(Object.keys(one)); image(one);
		const both = await tools.two({});
		text(both.text); image(both.images[1]); text(both.images.length);`, []tools.Tool{tools.ViewImage(nil), two})
	if !ok || len(out.Parts) != 5 {
		t.Fatalf("%v, %d parts: %.300s", ok, len(out.Parts), out)
	}
	if out.Parts[1].ImageURL != url || out.Parts[3].ImageURL != url {
		t.Error("the pictures are not the file's")
	}
	if a, b, c := out.Parts[0].Text, out.Parts[2].Text, out.Parts[4].Text; !strings.HasSuffix(a, "Output:\n[\"image_url\"]") || b != "both" || c != "2" {
		t.Errorf("the words are %q, %q, %q", a, b, c)
	}
}

// TestCodeModeStopped: the user stops the turn while a script waits for a
// call. The model reads how far the script got, and what the call said.
func TestCodeModeStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		send := tools.FinishOnCancel(tools.New(codexapi.FunctionTool("send", "Send.", json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}`)),
			func(ctx context.Context, a struct{ N int }) (string, error) {
				select {
				case <-ctx.Done():
					return "", errors.New("stopped before it was sent")
				case <-time.After(time.Minute):
					return fmt.Sprint("sent ", a.N), nil
				}
			}))
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		out, ok := scripted(t, ctx, tools.Turn{}, `for (let n = 1; n <= 9; n++) text(await tools.send({n}))`, []tools.Tool{send})
		if ok {
			t.Error("a success")
		}
		if got, want := out.String(), "Script aborted by user\nWall time 90.0 seconds\nOutput:\nsent 1\n"+
			"Calls it had made, which are not undone: send ×2 (1 failed)\n"+
			"Calls still running then:\n- send failed: stopped before it was sent"; got != want {
			t.Errorf("the model reads\n%s\nwant\n%s", got, want)
		}
	})
}

// TestForScripts: exec's description ends in what a script finds, and
// leaves out what it must not or cannot call.
func TestForScripts(t *testing.T) {
	ts := append(orders(), tools.CurrTime(), tools.Sleep(), tools.RequestUserInput(), tools.RequestUserInputAsync(), tools.WebRun(),
		tools.ExecCommand(), tools.ViewImage(nil), tools.CodeMode())
	reg := tools.MustRegistry(append(ts, tools.ToolSearch())...)
	specs := append(reg.Specs(), codexapi.HostedWebSearch(codexapi.WebSearch{}))
	later := deferredTools()
	specs = tools.ForScripts(specs, later)
	i := slices.IndexFunc(specs, func(t codexapi.Tool) bool { return t.Name == "exec" })
	_, list, _ := strings.Cut(specs[i].Description, "What it can call, and what each gives:\n")
	if want := `- tools.get_order(args): { id: number; total: number }
- tools.add_note(args): string
- tools.ask_price(string): string
- tools.clock__curr_time(args): string
- tools.web__run(args): string
- tools.exec_command(args): { exit_code?: number /* not there while the command runs */; output: string; session_id?: number /* there while it runs: for write_stdin */; wall_time_seconds: number }
- tools.view_image(args): { image_url: string /* the picture: for image() */; text?: string }
- the tools tool_search finds, too: shop.get_order is tools.shop__get_order`; list != want {
		t.Errorf("it can call\n%s\nwant\n%s", list, want)
	}
	if n := len(tools.ForScripts([]codexapi.Tool{tools.CodeMode().Spec(), tools.RequestUserInput().Spec()}, nil)); n != 1 {
		t.Errorf("with nothing to call, exec stays: %d tools", n)
	}
	other := codexapi.FunctionTool("exec", "The program's own.", noArgs)
	if got := tools.ForScripts([]codexapi.Tool{other}, nil); len(got) != 1 || got[0].Description != other.Description {
		t.Errorf("another exec became %+v", got)
	}
}

// TestCodeModeFinds: a tool the model had to look for is there under its
// namespace's name; exec, a question and a sleep are not.
func TestCodeModeFinds(t *testing.T) {
	ns := tools.Namespaced("shop", "The shop.", orders()[1])
	reg := tools.MustRegistry(ns...)
	ts := append(ns, tools.RequestUserInput(), tools.Sleep())
	out, _ := scripted(t, t.Context(), tools.Turn{}, `text(await tools.shop__add_note({text: "x"})); text(Object.keys(tools));`, ts)
	reads(t, out, completed+"noted: x\n[\"shop__add_note\"]")
	out, _ = scripted(t, t.Context(), tools.Turn{}, `text(Object.keys(tools)); await tools.exec("text(1)")`, orders()[1:2], reg.Specs()...)
	if got := out.String(); !strings.Contains(got, `["add_note","shop__add_note"]`) || !strings.Contains(got, "no member 'exec'") {
		t.Errorf("the model reads\n%s", got)
	}
}
