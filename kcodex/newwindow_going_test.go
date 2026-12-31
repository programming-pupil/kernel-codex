//go:build unix

package kcodex_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 107: what goes on when the model starts a new window.

// heardOf is each thing in says of what was started, whole.
func heardOf(in []codexapi.Item) (got []string) {
	for _, it := range in {
		if key, _ := fragment.HostKey(it); key == fragment.StartedEarlier {
			got = append(got, it.Output)
		}
	}
	return got
}

// TestNewWindowGoing: a server and a script go on, in the same session, and the calls that started
// them are gone. The model is told of each, at once, and that it was "before this window", for
// there is no summary. A question that has no answer stays, whole. In a session resumed the server
// and the script are gone, and it is told that.
func TestNewWindowGoing(t *testing.T) {
	dir := t.TempDir()
	m := &noting{Model: modeltest.New(t, startsOne("c1", dir), modeltest.Calls(script("c2", forever)),
		modeltest.Calls(modeltest.Call("c3", "request_user_input_async", `{"questions":[{"title":"1 号删吗？"}]}`)), modeltest.Answer("都在跑。"),
		modeltest.Calls(modeltest.Call("c4", "new_context", `{"note":"b 还没动。"}`)), modeltest.Answer("好了。"), modeltest.Answer("好。"))}
	cfg := shellConfig(m)
	cfg.Cwd, cfg.AskAsync, cfg.ToolMode, cfg.Tools = dir, true, kcodex.ToolModeCodeMode, append(cfg.Tools, kcodex.CodeMode(), kcodex.CodeModeWait(), kcodex.NewContext())
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	var done kcodex.Compacted
	if _, err := s.Run(t.Context(), "换个新窗口，改 b", func(ev kcodex.Event) {
		if ev, ok := ev.(kcodex.Compacted); ok {
			done = ev
		}
	}); err != nil {
		t.Fatal(err)
	}
	if want := (&kcodex.Going{Commands: []int{1000}, Scripts: []int{1}, Stored: 1}); !reflect.DeepEqual(done.Going, want) {
		t.Errorf("the user is told of %+v, want %+v", done.Going, want)
	}
	in := m.now()
	const text = "What was started before this window, and is still there:\nsession 1000: " + untilFile +
		"\nscript cell 1: store(\"bad\", [1, 2, 3]); yield_control(); await new Promise(f => setTimeout(f, 600000));\nstored by scripts, for load: \"bad\" (7 B)"
	if got := heardOf(in); !slices.Equal(got, []string{text}) {
		t.Errorf("the model is told %q\nwant %q", got, text)
	}
	if i := fragment.Last(in, fragment.NewWindow); i < 0 || !in[i+1].IsContextOutput() {
		t.Error("it does not come right after the window's first words")
	}
	if !slices.ContainsFunc(in, func(it codexapi.Item) bool { return it.CallID == "c3" && it.IsToolOutput() }) || slices.ContainsFunc(in, func(it codexapi.Item) bool { return it.CallID == "c1" || it.CallID == "c2" }) {
		t.Error("the question with no answer is to be there, whole, and the calls of the others not")
	}
	if got := s.RunningScripts(); !slices.Equal(got, []int{1}) {
		t.Errorf("the scripts that run: %v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.ResumeID(t.Context(), s.ID()))
	say(t, s, "三")
	got := heardOf(m.now())
	if len(got) != 2 || got[0] != text || !strings.HasPrefix(got[1], "Nothing that was started before this window is there any more") {
		t.Errorf("resumed, the model is told %q", got)
	}
}
