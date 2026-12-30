//go:build unix

package kcodex_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 100: what the model was given, once its conversation was made short.

// TestFoundToolOutlivesSummary: the model looked for a tool and called it. After the
// summary it calls it again, and need not look; after a second one, in the session resumed
// from its file, and in a fork. What it found besides, and did not call, it has not.
func TestFoundToolOutlivesSummary(t *testing.T) {
	for _, name := range []string{"gpt-5.5", "gpt-6-luna"} { // the second has its tools in the conversation
		t.Run(name, func(t *testing.T) {
			s := &shop{}
			sum := modeltest.Answer(summary)
			m := modeltest.New(t, modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer(wordy), sum,
				modeltest.Calls(refundCall("call_3")), modeltest.Answer(wordy), sum,
				modeltest.Calls(refundCall("call_4")), modeltest.Answer("退了。"),
				modeltest.Calls(refundCall("call_5")), modeltest.Answer("退了。"),
				modeltest.Calls(refundCall("call_6")), modeltest.Answer("退了。"))
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: name, Tools: s.tools(), ToolSearchFrom: 1, SessionsDir: filepath.Join(t.TempDir(), "sessions")})
			if err != nil {
				t.Fatal(err)
			}
			first := opened(t)(a.Start(t.Context()), nil)
			say(t, first, "给 O-1 退款")
			compacts(t, first)
			say(t, first, "O-2 也退")
			compacts(t, first)
			say(t, first, "O-3 也退")
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			again := opened(t)(a.ResumeID(t.Context(), first.ID()))
			say(t, again, "O-4 也退")
			say(t, opened(t)(a.Fork(t.Context(), again.ID(), kcodex.ForkParams{})), "O-5 也退")
			ps := m.Prompts()
			for _, n := range []int{4, 7, 9, 11} { // the first of a turn after a summary
				if got := found(ps[n]); !slices.Equal(got, []string{"billing.create_refund"}) {
					t.Errorf("request %d: it has found %q", n+1, got)
				}
				if got := given(t, ps[n]); !slices.Equal(got, fewOfShop) {
					t.Errorf("request %d has the tools %q", n+1, got)
				}
				in := ps[n].Input
				if i := slices.IndexFunc(in, func(it kcodex.Item) bool { return len(it.LoadedTools()) > 0 }); i > fragment.Last(in, fragment.ConversationSummary) {
					t.Errorf("request %d: it is after the summary", n+1)
				}
			}
			if len(s.ran) != 5 {
				t.Errorf("ran %q, want five refunds", s.ran)
			}
		})
	}
}

// TestFoundToolNow: the tool the model found and called is another by the time the
// conversation is made short, or gone. It has it as it is now, and nothing is said of how
// it was: it reads the conversation for the first time.
func TestFoundToolNow(t *testing.T) {
	wait := func(ns kcodex.DynamicTool, says string) kcodex.DynamicTool {
		for i := range ns.Tools {
			ns.Tools[i].DeferLoading, ns.Tools[i].Description = true, ns.Tools[i].Description+says
		}
		return ns
	}
	for name, tt := range map[string]struct {
		next kcodex.DynamicTool
		want string // its description; "": gone
	}{
		"another": {wait(till(), " Ask first."), "Ask first."},
		"gone":    {wait(closed(), ""), ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := &noting{Model: modeltest.New(t, modeltest.Calls(lookForRefund("c1")), tillCall("c2", "refund"), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))}
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", ToolSearchFrom: 1, RunDynamicTool: ranIt})
			if err != nil {
				t.Fatal(err)
			}
			s := opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{wait(till(), "")}}))
			say(t, s, "O-1 退款")
			replaceTools(t, s, tt.next)
			compacts(t, s)
			say(t, s, "二")
			var got string
			for _, it := range m.now() {
				for _, ns := range it.LoadedTools() {
					got += ns.Tools[0].Description
				}
			}
			if tt.want == "" && got != "" || !strings.HasSuffix(got, tt.want) {
				t.Errorf("it has found %q", got)
			}
			if kinds, _ := besides(t, m.now()); !slices.Equal(kinds, []string{"additional_tools", "tools"}) { // as a new session is
				t.Errorf("it is told %q", kinds)
			}
		})
	}
}

// TestBroughtOutlivesSummary: the program says once which file is open. After the summary
// the model knows it still, where it was said, and once; the program saying it again adds
// nothing, another file does; and once it is closed, the next summary is without it.
func TestBroughtOutlivesSummary(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, puppet)}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: filepath.Join(t.TempDir(), "sessions")})
	if err != nil {
		t.Fatal(err)
	}
	s := opened(t)(a.Start(t.Context()), nil)
	brings := func(words string, cs ...kcodex.Context) {
		t.Helper()
		in := kcodex.Input{kcodex.InputText(words)}
		for _, c := range cs {
			in = append(in, kcodex.InputContext(c))
		}
		if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, it := range m.now() {
			if key, ok := fragment.HostKey(it); ok {
				got = append(got, key+": "+it.Output)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: it was told %q, want %q", when, got, want)
		}
	}
	cart, tax := kcodex.Context{Key: "open_file", Text: "cart.py"}, kcodex.Context{Key: "open_file", Text: "tax.py"}
	brings("一", cart, kcodex.Context{Key: "ticket", Text: "打不开"})
	compacts(t, s)
	brings("二")
	check("after a summary", "open_file: cart.py", "ticket: 打不开")
	if in := m.now(); slices.ContainsFunc(in[fragment.Last(in, fragment.ConversationSummary):], func(it kcodex.Item) bool { return it.IsContextOutput() }) {
		t.Error("it is told after the summary")
	}
	brings("三", cart)
	check("said again", "open_file: cart.py", "ticket: 打不开")
	brings("四", tax, kcodex.Context{Key: "ticket"})
	compacts(t, s)
	brings("五")
	check("another file, and no ticket", "open_file: tax.py")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.ResumeID(t.Context(), s.ID()))
	brings("六", tax)
	check("resumed", "open_file: tax.py")
}
