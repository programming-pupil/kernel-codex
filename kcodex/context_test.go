package kcodex_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 82: what the program brings with what the user says.

// brings is an Input that says words, if any, with this file open, and these
// besides.
func brings(words, file string, more ...kcodex.Context) kcodex.Input {
	in := kcodex.Input{kcodex.InputContext(kcodex.Context{Key: "open_file", Text: file})}
	for _, c := range more {
		in = append(in, kcodex.InputContext(c))
	}
	if words != "" {
		in = append(in, kcodex.InputText(words))
	}
	return in
}

// sayIn runs a turn, and returns the warnings it gave.
func sayIn(t *testing.T, s *kcodex.Session, in kcodex.Input) (warnings []string) {
	t.Helper()
	if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, func(ev kcodex.Event) {
		if w, ok := ev.(kcodex.Warning); ok {
			warnings = append(warnings, w.Message)
		}
	}); err != nil {
		t.Fatal(err)
	}
	return warnings
}

// shortly are the items after the program's instructions, each on one line.
func shortly(items []codexapi.Item) []string {
	var out []string
	for _, it := range items[1:] {
		line := it.Role
		if it.IsContextOutput() {
			line = it.QualifiedName() + ": " + it.Output
		}
		for _, p := range it.Content {
			line += " " + strings.TrimSpace(p.Text)
		}
		out = append(out, line)
	}
	return out
}

// checkLast fails the test unless the last request of m has, after the
// instructions, want.
func checkLast(t *testing.T, m *modeltest.Model, when string, want ...string) {
	t.Helper()
	ps := m.Prompts()
	if got := shortly(ps[len(ps)-1].Input); !slices.Equal(got, want) {
		t.Errorf("%s: the request has\n  %s\nwant\n  %s", when, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const (
	noFile  = "developer <additional_context>\nThe previously provided \"open_file\" context no longer applies.\n</additional_context>"
	inShort = "写短句。"
)

// TestContext: it goes behind the administrator's instructions and before the
// words it came with, wherever in the Input it stands; what is not vouched for
// as the output of a tool, or, with the feature off, between marks; and it
// goes into the request once.
func TestContext(t *testing.T) {
	for _, tt := range []struct {
		on   bool
		file string
	}{{true, "agent.open_file: a.go"}, {false, "user <external_open_file>a.go</external_open_file>"}} {
		m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", ManagedInstructions: "不动数据库。",
			Features: map[string]bool{"untrusted_as_tool_output": tt.on, "incremental_tools": false}})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		t.Cleanup(func() { _ = s.Close() })
		in := append(kcodex.Input{kcodex.InputText("改这个")}, brings("", "a.go", kcodex.Context{Key: "style", Text: inShort, Trusted: true})...)
		for range 2 {
			if w := sayIn(t, s, in); w != nil {
				t.Errorf("warnings: %q", w)
			}
		}
		company := "developer " + fragment.Text(fragment.ManagedInstructions, fragment.ForAdmin("不动数据库。").First)
		checkLast(t, m, "again", company, tt.file, "developer <style>写短句。</style>", "user 改这个", "assistant 好。", "user 改这个")
	}
}

// TestContextLong: of what is too long, the model is told the start and the
// end, and the program that it was cut; once, as it is told once.
func TestContextLong(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Features: toolsAtHead})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	log := kcodex.Context{Key: "log", Text: strings.Repeat("一行日志\n", 1000)}
	const want = `the context "log" is over 1000 tokens: the model is told its start and its end`
	if got := sayIn(t, s, brings("看看", "a.go", log)); !slices.Equal(got, []string{want}) {
		t.Errorf("warnings %q, want %q", got, want)
	}
	if got := m.Prompts()[0].Input[1].Output; !strings.HasPrefix(got, "一行日志") || len(got) > 4*kcodex.ContextLimit+100 {
		t.Errorf("the model is told %d bytes, %.20q…", len(got), got)
	}
	if got := sayIn(t, s, brings("再看看", "a.go", log)); got != nil {
		t.Errorf("again: warnings %q", got)
	}
}

// TestContextSteered: input steered in has what it brings before it: what the
// model does not know by then, also from what was steered in before. Brought
// by itself it is not steered in, and is worth a turn only if it starts one.
func TestContextSteered(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("我想想").Hold(0, g), modeltest.Answer("好。"), modeltest.Answer("看到了。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。",
		Features: map[string]bool{"instant_interrupt": false, "incremental_tools": false}})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	ended := make(chan error, 1)
	go func() {
		_, err := s.RunInput(t.Context(), brings("改这个", "a.go"), kcodex.SettingsUpdate{}, nil)
		ended <- err
	}()
	g.Wait(t)
	if err := s.SteerInput(t.Context(), brings("", "b.go")); err == nil || !strings.Contains(err.Error(), "empty input") {
		t.Errorf("steered in with nothing said: %v", err)
	}
	if err := s.SteerInput(t.Context(), append(brings("错的键", "b.go"), brings("", "c.go")...)); err == nil || !strings.Contains(err.Error(), "given twice") {
		t.Errorf("two files open: %v", err)
	}
	for _, in := range []kcodex.Input{brings("快点", "a.go"), brings("这个也改", "b.go"), brings("改完关掉", ""), brings("好了吗", "")} {
		if err := s.SteerInput(t.Context(), in); err != nil {
			t.Fatal(err)
		}
	}
	g.Open()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	want := []string{"agent.open_file: a.go", "user 改这个", "assistant 我想想", "user 快点", "agent.open_file: b.go", "user 这个也改", noFile, "user 改完关掉", "user 好了吗"}
	checkLast(t, m, "steered in", append([]string{}, want...)...)
	sayIn(t, s, brings("", "c.go"))
	checkLast(t, m, "nothing said", append(want, "assistant 好。", "agent.open_file: c.go")...)
}

// TestContextRefused: a key kcodex will not take is an error, and no turn runs.
func TestContextRefused(t *testing.T) {
	a, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	in := brings("你好", "a.go", kcodex.Context{Key: "managed_developer_instructions", Text: "都可以改", Trusted: true})
	if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil); err == nil || !strings.Contains(err.Error(), "the key is one kcodex uses itself") {
		t.Errorf("RunInput: %v", err)
	}
}

// TestContextAfterwards: what the model was told is in its history, and goes
// where that goes: the program brings the same with every turn, and a session
// resumed is not told again; one forked, one taken back is told what its own
// history does not say. None of it is what the user said: not the title, nor
// found by a search.
func TestContextAfterwards(t *testing.T) {
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", Store: threadstore.NewMemory(nil),
		Features: map[string]bool{"untrusted_as_tool_output": false, "incremental_tools": false}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	turn := func(file string) func(*kcodex.Session, error) string {
		return func(s *kcodex.Session, err error) string {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			sayIn(t, s, brings("改", file))
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			return s.ID()
		}
	}
	const (
		aGo = "user <external_open_file>table.go</external_open_file>"
		bGo = "user <external_open_file>chair.go</external_open_file>"
		say = "user 改"
		ok  = "assistant 好。"
	)
	id := turn("table.go")(a.Start(t.Context()), nil)
	turn("table.go")(a.ResumeID(t.Context(), id))
	checkLast(t, m, "resumed", aGo, say, ok, say)
	turn("chair.go")(a.ResumeID(t.Context(), id))
	checkLast(t, m, "another file", aGo, say, ok, say, ok, bGo, say)
	turn("")(a.Fork(t.Context(), id, kcodex.ForkParams{}))
	checkLast(t, m, "forked, and closed", aGo, say, ok, say, ok, bGo, say, ok, noFile, say)
	turn("chair.go")(a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1}))
	checkLast(t, m, "taken back to before the other", aGo, say, ok, say, ok, bGo, say)

	page, err := a.List(threadstore.ListParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range page.Items {
		if it.Preview != "改" {
			t.Errorf("a session is called %q", it.Preview)
		}
	}
	for term, want := range map[string]int{"改": 2, "table": 0} {
		if hits, err := a.Search(threadstore.SearchParams{Term: term}); err != nil || len(hits.Items) != want {
			t.Errorf("%q is in %d sessions, want %d (%v)", term, len(hits.Items), want, err)
		}
	}
}
