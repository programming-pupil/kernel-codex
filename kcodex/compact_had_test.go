//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spill"
)

// Lesson 100: where what the model was given is, once it is not in its conversation.

// hadIn is what the model is told of that in items: the lines, without the first; there is
// no more than one such item. The paths are without home.
func hadIn(t *testing.T, items []kcodex.Item, home string) (lines []string) {
	t.Helper()
	n := 0
	for i, it := range items {
		if key, _ := fragment.HostKey(it); key != fragment.HadEarlier {
			continue
		}
		if n++; n > 1 {
			t.Error("it is told twice")
		}
		if i < fragment.Last(items, fragment.ConversationSummary) {
			t.Error("it is before the summary")
		}
		head, list, _ := strings.Cut(fragment.HostText(it), "\n")
		if head != "What you had before the summary, and where it still is:" {
			t.Errorf("it starts %q", head)
		}
		lines = strings.Split(strings.ReplaceAll(list, home+"/", ""), "\n")
	}
	return lines
}

// hoarder is a session that does what the user says (puppet), with tools that say a lot,
// and its files in home.
func hoarder(t *testing.T, change ...func(*kcodex.Config)) (home string, m *noting, a *kcodex.Agent) {
	t.Helper()
	home = t.TempDir()
	m = &noting{Model: modeltest.NewFunc(t, puppet)}
	list := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "list", Description: "Lists.", Parameters: json.RawMessage(`{"type":"object","properties":{"of":{"type":"string"}}}`)},
		func(_ context.Context, a struct{ Of string }) (string, error) {
			var b strings.Builder
			for i := range 3000 {
				fmt.Fprintf(&b, "%s-%d 2031-05-05 17:02:00 store=S02\n", a.Of, i)
			}
			return b.String(), nil
		})
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Cwd: home, SessionsDir: filepath.Join(home, "sessions"), OutputsDir: filepath.Join(home, "outputs"),
		BypassApprovals: true, Tools: []kcodex.Tool{list, kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.ViewImage(nil), kcodex.CodeMode()}, ToolMode: kcodex.ToolModeCodeMode}
	for _, f := range change {
		f(&cfg)
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	return home, m, a
}

const lots = `i=0; while [ $i -lt 3000 ]; do i=$((i+1)); echo "$i of 3000, all of them sent"; done`

// TestSavedOutputsOutliveSummary goes through what prints more than the model reads: a
// command, one that runs on, a tool, a script. Each has a file, and once the conversation
// is made short the model is told which is which; in what is made of that, too, as long as
// the file is there. A session resumed has them, and so has a fork.
func TestSavedOutputsOutliveSummary(t *testing.T) {
	home, m, a := hoarder(t)
	s := opened(t)(a.Start(t.Context()), nil)
	command, _ := json.Marshal(map[string]any{"cmd": lots})
	says := func(words string) {
		t.Helper()
		say(t, s, words)
	}
	says("exec_command " + string(command))
	says(`exec_command {"cmd":"read a; ` + strings.ReplaceAll(lots, `"`, `\"`) + `; sleep 600","tty":true,"yield_time_ms":250}`)
	says(`write_stdin {"session_id":1001,"chars":"go\n","yield_time_ms":1000}`)
	says(`list {"of":"客"}`)
	says(`exec {"code":"text(await tools.list({of: \"a\"}));"}`)
	files := map[string]string{}
	for _, it := range m.now() {
		for _, n := range spill.Notes(it.Result().String()) {
			files[it.CallID] = n.Path
		}
	}
	if len(files) != 4 {
		t.Fatalf("%d outputs were saved: %q", len(files), files)
	}
	compacts(t, s)
	says("一")
	dir := "outputs/" + s.ID()
	running := `read a; ` + lots + `; sleep 600`
	want := []string{
		fmt.Sprintf(`all 3,000 lines of %q: "%s/1.txt"`, lots, dir),
		fmt.Sprintf(`lines so far of %q: "%s/2.txt"`, running, dir),
		fmt.Sprintf(`all 3,000 lines of list "{\"of\":\"客\"}": "%s/3.txt"`, dir),
		fmt.Sprintf(`lines of the script "text(await tools.list({of: \"a\"}));": "%s/4.txt"`, dir),
	}
	check := func(when string, want []string) {
		t.Helper()
		got := hadIn(t, m.now(), home)
		if !slices.EqualFunc(got, want, strings.HasSuffix) { // how many there were by then is not for the test to say
			t.Errorf("%s: told\n%s\nwant\n%s", when, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	check("made short", want)
	compacts(t, s)
	says("二")
	check("made short again", want)

	old := s
	s = opened(t)(a.Fork(t.Context(), old.ID(), kcodex.ForkParams{}))
	says(`list {"of":"b"}`)
	compacts(t, s)
	says("三")
	check("in a fork", append(slices.Clone(want), fmt.Sprintf(`all 3,000 lines of list "{\"of\":\"b\"}": "outputs/%s/1.txt"`, s.ID())))

	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, dir, "3.txt")); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.ResumeID(t.Context(), old.ID()))
	says("四")
	compacts(t, s)
	says("五")
	check("resumed, and one is gone", slices.Delete(slices.Clone(want), 2, 3))
}

// TestSavedOutputKeepsItsName: a command is over that was not when the conversation was made
// short, and prints more on the way. Its call is gone, and so is its session; what it was
// called the last time is what it is called.
func TestSavedOutputKeepsItsName(t *testing.T) {
	home, m, a := hoarder(t)
	s := opened(t)(a.Start(t.Context()), nil)
	command := `read a; ` + lots + `; read a; ` + lots
	call, _ := json.Marshal(map[string]any{"cmd": command, "tty": true, "yield_time_ms": 250})
	say(t, s, "exec_command "+string(call))
	for _, c := range []struct {
		wait int // the last time until it is over, however long a busy machine takes
		want string
	}{{1000, `lines so far of %q: "outputs/%s/1.txt"`}, {30000, `lines of %q: "outputs/%s/1.txt"`}} {
		say(t, s, fmt.Sprintf(`write_stdin {"session_id":1000,"chars":"go\n","yield_time_ms":%d}`, c.wait))
		compacts(t, s)
		say(t, s, "好")
		if got, want := hadIn(t, m.now(), home), fmt.Sprintf(c.want, command, s.ID()); len(got) != 1 || !strings.HasSuffix(got[0], want) {
			t.Errorf("told %q, want %q", got, want)
		}
	}
}

// TestHadMost: of many the last are told, and how many there were before; what is asked for
// again is one of the last then. The next time counts on.
func TestHadMost(t *testing.T) {
	home, m, a := hoarder(t)
	s := opened(t)(a.Start(t.Context()), nil)
	for i := range 7 {
		if err := os.WriteFile(filepath.Join(home, fmt.Sprintf("%d.png", i)), gray(t, 8, 8), 0o600); err != nil {
			t.Fatal(err)
		}
		say(t, s, fmt.Sprintf(`list {"of":"%d"}`, i))
		say(t, s, fmt.Sprintf(`view_image {"path":"%d.png"}`, i))
	}
	say(t, s, `view_image {"path":"1.png"}`)
	check := func(outputs, pictures int, of []int, at []int) {
		t.Helper()
		if got, want := compacts(t, s).Still, (&kcodex.Still{Outputs: 5, Pictures: 5}); !reflect.DeepEqual(got, want) {
			t.Errorf("the user is told of %+v, want %+v", got, want)
		}
		say(t, s, "好")
		want := []string{fmt.Sprintf("%d saved outputs from before these, not listed", outputs)}
		for _, i := range of {
			want = append(want, fmt.Sprintf(`all 3,000 lines of list "{\"of\":\"%d\"}": "outputs/%s/%d.txt"`, i, s.ID(), i+1))
		}
		want = append(want, fmt.Sprintf("%d pictures from before these, not listed", pictures))
		for _, i := range at {
			want = append(want, fmt.Sprintf(`picture: "%d.png"`, i))
		}
		if got := hadIn(t, m.now(), home); !slices.Equal(got, want) {
			t.Errorf("told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	check(2, 2, []int{2, 3, 4, 5, 6}, []int{3, 4, 5, 6, 1})
	say(t, s, `list {"of":"7"}`)
	check(3, 2, []int{3, 4, 5, 6, 7}, []int{3, 4, 5, 6, 1})
}

// TestPicturesOutliveSummary: one looked at in a call, one in a script, one the user sent
// whose message stays, with its path, and so need not be told of. One in no file, and
// one that is gone, are not.
func TestPicturesOutliveSummary(t *testing.T) {
	for name, features := range map[string]map[string]bool{"an output": nil, "a message": {"untrusted_as_tool_output": false}} {
		t.Run(name, func(t *testing.T) {
			home, m, a := hoarder(t, func(c *kcodex.Config) { c.Features = features })
			for _, name := range []string{"a.png", "b.png", "gone.png", "sent.png"} {
				if err := os.WriteFile(filepath.Join(home, name), gray(t, 8, 8), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := opened(t)(a.Start(t.Context()), nil)
			in := kcodex.Input{kcodex.InputText("看"), kcodex.InputFile(filepath.Join(home, "sent.png")), kcodex.InputImage(gray(t, 9, 9))}
			if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
				t.Fatal(err)
			}
			say(t, s, `view_image {"path":"gone.png"}`)
			say(t, s, `exec {"code":"for (const i of [await tools.view_image({path: \"b.png\"})]) image(i);"}`)
			say(t, s, fmt.Sprintf(`view_image {"path":%q}`, filepath.Join(home, "a.png")))
			if err := os.Remove(filepath.Join(home, "gone.png")); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				compacts(t, s)
				say(t, s, "好")
				if got, want := hadIn(t, m.now(), home), []string{`picture: "b.png"`, `picture: "a.png"`}; !slices.Equal(got, want) {
					t.Errorf("told %q, want %q", got, want)
				}
				if slices.ContainsFunc(m.now(), codexapi.Item.IsContextOutput) != (name == "an output") {
					t.Errorf("not told in %s", name)
				}
			}
		})
	}
}

// TestHadNothing: there is not a word of it if there is nothing to say, or nothing to look
// with.
func TestHadNothing(t *testing.T) {
	home, m, a := hoarder(t, func(c *kcodex.Config) { c.Tools, c.ToolMode = c.Tools[:1], "" })
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, `list {"of":"a"}`)
	compacts(t, s)
	say(t, s, "好")
	if got := hadIn(t, m.now(), home); got != nil || slices.ContainsFunc(m.now(), codexapi.Item.IsContextOutput) {
		t.Errorf("told %q", got)
	}
}

// TestHadGoesOnWithLess: a session that goes on with less than it had is told of what there is
// a tool for. A model that sees nothing is told of the picture all the same: view_image says
// so itself, and the next model may see, while what a summary left out stays out.
func TestHadGoesOnWithLess(t *testing.T) {
	const file, picture = `all 3,000 lines of list "{\"of\":\"a\"}": "outputs/%s/1.txt"`, `picture: "a.png"`
	for name, tt := range map[string]struct {
		model func(*models.Info)
		tools int
		want  []string
	}{
		"with all of it":             {func(*models.Info) {}, 4, []string{file, picture}},
		"a model without a shell":    {func(m *models.Info) { m.ShellType = models.ShellDisabled }, 4, []string{picture}},
		"a model that sees nothing":  {func(m *models.Info) { m.InputModalities = []string{"text"} }, 4, []string{file, picture}},
		"no tool to look at it with": {func(*models.Info) {}, 3, []string{file}},
	} {
		t.Run(name, func(t *testing.T) {
			home, _, a := hoarder(t, func(c *kcodex.Config) { c.ToolMode = "" })
			if err := os.WriteFile(filepath.Join(home, "a.png"), gray(t, 8, 8), 0o600); err != nil {
				t.Fatal(err)
			}
			s := opened(t)(a.Start(t.Context()), nil)
			say(t, s, `list {"of":"a"}`)
			say(t, s, `view_image {"path":"a.png"}`)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			_, m, a := hoarder(t, func(c *kcodex.Config) {
				all := models.BundledCatalog()
				for i := range all.Models {
					tt.model(&all.Models[i])
				}
				c.Catalog, c.Cwd, c.SessionsDir, c.OutputsDir = &all, home, filepath.Join(home, "sessions"), filepath.Join(home, "outputs")
				c.Tools, c.ToolMode = c.Tools[:tt.tools], ""
			})
			s = opened(t)(a.ResumeID(t.Context(), s.ID()))
			compacts(t, s)
			say(t, s, "好")
			var want []string
			for _, l := range tt.want {
				want = append(want, strings.Replace(l, "%s", s.ID(), 1))
			}
			if got := hadIn(t, m.now(), home); !slices.Equal(got, want) {
				t.Errorf("told %q, want %q", got, want)
			}
		})
	}
}

// toolsIn are the names of the tools in lines, as scripts call them (hadIn).
func toolsIn(lines []string) (names []string) {
	for _, l := range lines {
		if name, ok := strings.CutPrefix(l, "tools."); ok {
			name, _, _ = strings.Cut(name, "(")
			names = append(names, name)
		}
	}
	return names
}

// TestScriptToolsOutliveSummary: a script called tools that the model had looked for. How
// it did is told after the summary, and after the next; so is what it called since, as the
// last. What it found and passed over is not, nor a tool that exec tells of. If the model
// can call them itself, and has them as it found them, that is all it has.
func TestScriptToolsOutliveSummary(t *testing.T) {
	const refund = "// Give money back.\ntools.billing__create_refund(args?: { order_id?: string }): string"
	for name, mode := range map[string]string{"scripts alone": kcodex.ToolModeCodeModeOnly, "beside the tools": kcodex.ToolModeCodeMode} {
		t.Run(name, func(t *testing.T) {
			shop := &shop{}
			home, m, a := hoarder(t, func(c *kcodex.Config) {
				c.Tools, c.ToolMode, c.ToolSearchFrom = append(shop.tools(), kcodex.CodeMode()), mode, 1
			})
			s := opened(t)(a.Start(t.Context()), nil)
			told := func() []string { return hadIn(t, m.now(), home) }
			say(t, s, `exec {"code":"text(await tools.tool_search({query: \"refund invoice\"})); await tools.note({});"}`)
			if still := compacts(t, s).Still; still != nil {
				t.Errorf("the user is told of %+v", still)
			}
			say(t, s, "好")
			if got := told(); got != nil {
				t.Errorf("it has called none, and is told %q", got)
			}
			say(t, s, `exec {"code":"await tools.note({}); text(await tools.billing__create_refund({order_id: \"O-1\"}));"}`)
			compacts(t, s)
			say(t, s, "好")
			if got, want := strings.Join(told(), "\n"), "tools you found, and called in scripts:\n"+refund; got != want {
				t.Errorf("told\n%s\nwant\n%s", got, want)
			}
			say(t, s, `exec {"code":"await tools.parcels__track({}); await tools.parcels__lost?.({});"}`)
			for range 2 {
				compacts(t, s)
				say(t, s, "好")
				if got, want := toolsIn(told()), []string{"billing__create_refund", "parcels__track", "parcels__lost"}; !slices.Equal(got, want) {
					t.Errorf("told of %q, want %q", got, want)
				}
			}
			if len(shop.ran) != 5 {
				t.Errorf("ran %q", shop.ran)
			}
			if mode == kcodex.ToolModeCodeMode {
				m.Model = modeltest.New(t, modeltest.Calls(lookForRefund("c1")), modeltest.Calls(refundCall("c2")), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))
				say(t, s, "O-2 也退")
				if got, want := compacts(t, s).Still, (&kcodex.Still{Tools: []string{"billing.create_refund", "parcels__track", "parcels__lost"}}); !reflect.DeepEqual(got, want) {
					t.Errorf("the user is told of %+v, want %+v", got, want)
				}
				say(t, s, "好")
				if got := toolsIn(told()); !slices.Equal(got, []string{"parcels__track", "parcels__lost"}) {
					t.Errorf("one it has as it found it: told of %q", got)
				}
			}
		})
	}
}

// TestScriptToolsMost: eight are told of, the last ones called; and one that the program
// has taken back is not.
func TestScriptToolsMost(t *testing.T) {
	ns := kcodex.DynamicTool{Type: "namespace", Name: "many", Description: "Many."}
	for i := range 10 {
		ns.Tools = append(ns.Tools, kcodex.DynamicTool{Type: "function", Name: fmt.Sprintf("t%d", i), Description: "One of many.", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`), DeferLoading: true})
	}
	home, m, a := hoarder(t, func(c *kcodex.Config) {
		c.Tools, c.ToolMode, c.ToolSearchFrom, c.RunDynamicTool = []kcodex.Tool{kcodex.CodeMode()}, kcodex.ToolModeCodeModeOnly, 1, ranIt
	})
	s := opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{ns}}))
	for i := range 10 {
		say(t, s, fmt.Sprintf(`exec {"code":"await tools.many__t%d();"}`, i))
	}
	say(t, s, `exec {"code":"await tools.many__t1();"}`)
	compacts(t, s)
	say(t, s, "好")
	if got, want := toolsIn(hadIn(t, m.now(), home)), []string{"many__t3", "many__t4", "many__t5", "many__t6", "many__t7", "many__t8", "many__t9", "many__t1"}; !slices.Equal(got, want) {
		t.Errorf("told of %q, want %q", got, want)
	}
	ns.Tools = ns.Tools[:5]
	replaceTools(t, s, ns)
	compacts(t, s)
	say(t, s, "好")
	if got, want := toolsIn(hadIn(t, m.now(), home)), []string{"many__t3", "many__t4", "many__t1"}; !slices.Equal(got, want) {
		t.Errorf("some are gone: told of %q, want %q", got, want)
	}
}

// TestScriptToolsAnotherModel: the model that found the tool had it as it was found, still
// after a summary; the one that goes on has scripts alone, and no use for that. It is told how
// they call it; and what was found stays, for the first, once it is back.
func TestScriptToolsAnotherModel(t *testing.T) {
	all := models.BundledCatalog()
	for i := range all.Models {
		switch all.Models[i].Slug {
		case "gpt-6-luna":
			all.Models[i].ToolMode = kcodex.ToolModeCodeMode
		case "gpt-6.1-sol":
			all.Models[i].ToolMode = kcodex.ToolModeCodeModeOnly
		}
	}
	shop := &shop{}
	home, m, a := hoarder(t, func(c *kcodex.Config) {
		c.Tools, c.ToolMode, c.ToolSearchFrom, c.Catalog = append(shop.tools(), kcodex.CodeMode()), "", 1, &all
		c.Model.(*noting).Model = modeltest.New(t, modeltest.Calls(lookForRefund("c1")), modeltest.Calls(refundCall("c2")), modeltest.Answer(wordy), modeltest.Answer(summary),
			modeltest.Answer("好。"), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"), modeltest.Answer(wordy))
	})
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, "O-1 退款")
	for _, tt := range []struct {
		model string
		told  []string
	}{{"gpt-6-luna", nil}, {"gpt-6.1-sol", []string{"billing__create_refund"}}, {"gpt-6-luna", nil}} {
		if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(tt.model)}); err != nil {
			t.Fatal(err)
		}
		compacts(t, s)
		say(t, s, "好")
		var got []string
		for _, it := range m.now() {
			for _, lt := range it.LoadedTools() {
				got = append(got, lt.QualifiedNames()...)
			}
		}
		if told := toolsIn(hadIn(t, m.now(), home)); !slices.Equal(got, []string{"billing.create_refund"}) || !slices.Equal(told, tt.told) {
			t.Errorf("%s has found %q, and is told of %q, want %q", tt.model, got, told, tt.told)
		}
		say(t, s, "再说")
	}
}
