package kcodex_test

import (
	"errors"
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

// Lesson 82: what others add to what the model is told.

// saidAs is what items say as k, each on one line.
func saidAs(items []codexapi.Item, k fragment.Kind) []string {
	var out []string
	for body := range fragment.Said(items, k) {
		out = append(out, strings.Join(strings.Fields(body), " "))
	}
	return out
}

// adding is one who adds to the instructions, for the whole session.
type adding struct {
	kind           fragment.Kind
	set            func(c *kcodex.Config, text string)
	replaced, gone string // before the text, told in place of another; and for none
}

var addings = []adding{
	{fragment.DeveloperInstructions, func(c *kcodex.Config, text string) { c.DeveloperInstructions = text },
		"These developer instructions replace all previously provided developer instructions. ",
		"The previously provided developer instructions no longer apply."},
	{fragment.ManagedInstructions, func(c *kcodex.Config, text string) { c.ManagedInstructions = text },
		"These managed developer instructions replace all previously provided managed developer instructions. ",
		"The previously provided managed developer instructions no longer apply."},
}

// TestAddedInOrder: the user's own instructions come right after the
// program's; then the rules of the project and where that is; the
// administrator's last, each in the voice it has.
func TestAddedInOrder(t *testing.T) {
	top := twoProjects(t)
	m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。"))
	cfg := withRules(m, top, "shop")
	cfg.Environment, cfg.Features = &kcodex.Environment{NoTime: true}, nil // the tools among them (Lesson 85)
	cfg.DeveloperInstructions, cfg.ManagedInstructions = "  注释用英文写。\n", "不动数据库。"
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	say(t, s, "在吗")
	say(t, s, "还在吗")
	for i, p := range m.Prompts() {
		var got []string
		for _, it := range p.Input {
			if it.Type == "additional_tools" { // Lesson 85
				got = append(got, it.Role+" the tools")
				continue
			}
			line, _, _ := strings.Cut(strings.TrimSpace(it.Content[0].Text), "\n")
			got = append(got, it.Role+" "+strings.ReplaceAll(line, top, ""))
		}
		want := []string{"developer 你是木匠。", "developer the tools", "developer <developer_instructions>", "user # AGENTS.md instructions for /shop",
			"user <environment_context>", "developer <managed_developer_instructions>", "user 在吗"}
		if i == 1 {
			want = append(want, "assistant 在。", "user 还在吗") // and none of it again
		}
		if !slices.Equal(got, want) {
			t.Errorf("request %d is\n  %s\nwant\n  %s", i, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
	if got := saidAs(m.Prompts()[0].Input, fragment.DeveloperInstructions); !slices.Equal(got, []string{"注释用英文写。"}) {
		t.Errorf("the user's own are told as %q", got)
	}
}

// TestAddedAfterwards: what the model was told is in its history, and goes
// where that goes: a session resumed is told of nothing that is as it was, and
// once of what is not; so is one forked, and one taken back.
func TestAddedAfterwards(t *testing.T) {
	for _, by := range addings {
		t.Run(string(by.kind), func(t *testing.T) {
			m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
			store := threadstore.NewMemory(nil)
			agent := func(text string) *kcodex.Agent {
				cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", Store: store}
				by.set(&cfg, text)
				a, err := kcodex.New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				return a
			}
			turn := func(s *kcodex.Session, err error) string {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				say(t, s, "接着干")
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				return s.ID()
			}
			check := func(when string, want ...string) {
				t.Helper()
				ps := m.Prompts()
				if got := saidAs(ps[len(ps)-1].Input, by.kind); !slices.Equal(got, want) {
					t.Errorf("%s: told\n  %s\nwant\n  %s", when, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
				}
			}
			first, second := "桌腿先刨。", by.replaced+"桌面先刨。"
			id := turn(agent("桌腿先刨。").Start(t.Context()), nil)
			check("started", first)
			turn(agent("桌腿先刨。\n").ResumeID(t.Context(), id))
			check("resumed", first)
			for range 2 {
				turn(agent("桌面先刨。").ResumeID(t.Context(), id))
				check("resumed with others, and again", first, second)
			}
			turn(agent("桌面先刨。").Fork(t.Context(), id, kcodex.ForkParams{}))
			check("forked", first, second)
			turn(agent("").Fork(t.Context(), id, kcodex.ForkParams{}))
			check("forked, with none any more", first, second, by.gone)
			for range 2 {
				turn(agent(" \n").ResumeID(t.Context(), id))
				check("resumed with none, and again", first, second, by.gone)
			}
			turn(agent("桌腿先刨。").ResumeID(t.Context(), id))
			check("resumed with the first", first, second, by.gone, first)
			turn(agent("桌腿先刨。").Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 4}))
			check("taken back to when it had the second", first, second, by.replaced+first)
			turn(agent("").Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 2}))
			check("taken back to when it had the first", first, by.gone)
		})
	}
}

// TestAddedSuspended: a turn suspended goes on in a process that was given
// others: its next request says so.
func TestAddedSuspended(t *testing.T) {
	for _, by := range addings {
		g := modeltest.NewGate()
		m := modeltest.New(t, modeltest.Answer("读完了。").Hold(0, g), modeltest.Answer("读完了。"))
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: threadstore.NewMemory(nil), Features: toolsAtHead}
		by.set(&cfg, "桌腿先刨。")
		suspended(t, cfg, g, func(c *kcodex.Config) { by.set(c, "桌面先刨。") }, kcodex.Input{kcodex.InputText("把图纸读一遍")})
		in := m.Prompts()[1].Input
		if got, want := saidAs(in, by.kind), []string{"桌腿先刨。", by.replaced + "桌面先刨。"}; !slices.Equal(got, want) {
			t.Errorf("%s: gone on with: told %q, want %q", by.kind, got, want)
		}
		if len(in) != 3 || in[1].Content[0].Text != "把图纸读一遍" {
			t.Errorf("%s: the request going on is %+v", by.kind, in)
		}
	}
}

// suspended starts a session with cfg, says in, suspends the turn while its
// first reply, held at g, is on its way, and goes on with it in another agent,
// with cfg as change leaves it.
func suspended(t *testing.T, cfg kcodex.Config, g *modeltest.Gate, change func(*kcodex.Config), in kcodex.Input) {
	t.Helper()
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	ended := make(chan error, 1)
	go func() {
		_, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil)
		ended <- err
	}()
	g.Wait(t)
	turn, err := s.Suspend(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := <-ended; !errors.Is(err, kcodex.ErrSuspended) {
		t.Fatalf("Run: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	change(&cfg)
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	next, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	if _, err := next.Recover(t.Context(), turn, nil); err != nil {
		t.Fatal(err)
	}
}

// TestManagedInstructionsTooLong: ten thousand tokens are told, with all that
// is said around them; one byte more, and there is no agent, not one that was
// told half of a rule.
func TestManagedInstructionsTooLong(t *testing.T) {
	around := fragment.Text(fragment.ManagedInstructions, fragment.ForAdmin("a").Next)
	for _, more := range []int{0, 1} {
		cfg := kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna",
			ManagedInstructions: strings.Repeat("a", 40_000-len(around)+1+more)}
		_, err := kcodex.New(cfg)
		if more == 0 && err != nil {
			t.Errorf("40,000 bytes: %v", err)
		}
		const want = "kcodex: Config.ManagedInstructions exceeds the model-context limit of 10000 estimated tokens (10001 including context markers)"
		if more == 1 && (err == nil || err.Error() != want) {
			t.Errorf("40,001 bytes: %v, want %s", err, want)
		}
	}
}

// TestSessionRules: a program's own rules for the session are told where those
// of AGENTS.md are, also with no file to read; the program changes them, and a
// session resumed is told. Too long, and there is no agent.
func TestSessionRules(t *testing.T) {
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", Store: threadstore.NewMemory(nil),
		AgentsMD: &kcodex.AgentsMD{NoProject: true, Session: "这一页只读，说要改什么，别动手。"}}
	id := ""
	for i, tt := range []struct{ now, last string }{
		{"这一页只读，说要改什么，别动手。", "这一页只读，说要改什么，别动手。"},
		{"这一页只读，说要改什么，别动手。\n", "这一页只读，说要改什么，别动手。"},
		{"可以动手了。", replaced + "可以动手了。"},
		{"", noLonger},
	} {
		cfg.AgentsMD.Session = tt.now
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		if id != "" {
			_ = s.Close()
			if s, err = a.ResumeID(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}
		id = s.ID()
		say(t, s, "接着干")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		told := toldRules(m.Prompts()[i], "\x00")
		if want := []int{1, 1, 2, 3}[i]; len(told) != want || told[want-1] != tt.last {
			t.Errorf("%d: told %q, want %d, the last %q", i, told, want, tt.last)
		}
	}
	cfg.AgentsMD.Session = strings.Repeat("a", 40_001)
	if _, err := kcodex.New(cfg); err == nil || !strings.HasPrefix(err.Error(), "kcodex: Config.AgentsMD: the session's instructions exceed the limit") {
		t.Errorf("too long: %v", err)
	}
}
