//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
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
		Tools: []kcodex.Tool{list, kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.ViewImage(nil), kcodex.CodeMode()}, ToolMode: kcodex.ToolModeCodeMode}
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
		compacts(t, s)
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
