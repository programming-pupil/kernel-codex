package kcodex_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 81: the rules the model is told, and when again.

// write makes the files under top, by their paths; "" removes one.
func write(t *testing.T, top string, files map[string]string) {
	t.Helper()
	for path, text := range files {
		full := filepath.Join(top, path)
		err := os.MkdirAll(filepath.Dir(full), 0o777)
		if err == nil && text == "" {
			err = os.Remove(full)
		} else if err == nil {
			err = os.WriteFile(full, []byte(text), 0o666)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// twoProjects are a home with the user's own rules, and two projects, the
// first with rules of its own.
func twoProjects(t *testing.T) string {
	top := t.TempDir()
	write(t, top, map[string]string{"home/AGENTS.md": "用中文回答。\n", "shop/.git/HEAD": "ref: refs/heads/main\n", "shop/AGENTS.md": "测试跑 make check。\n",
		"shop/api/AGENTS.md": "gen/ 是生成的。\n", "blog/.git/HEAD": "ref: refs/heads/main\n"})
	return top
}

// withRules is a Config whose sessions work in dir, under top, and are told
// its rules.
func withRules(m kcodex.Model, top, dir string) kcodex.Config {
	return kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", Cwd: filepath.Join(top, dir),
		AgentsMD: &kcodex.AgentsMD{Home: filepath.Join(top, "home")}}
}

// toldRules are the messages of a request that tell the rules, short: without
// the marks and top, on one line.
func toldRules(p model.Prompt, top string) []string {
	var out []string
	for _, it := range p.Input {
		if it.Type != "message" || it.Role != "user" {
			continue
		}
		body, ok := strings.CutPrefix(it.Content[0].Text, "# AGENTS.md instructions")
		if !ok {
			continue
		}
		body = strings.NewReplacer(top, "", "\n<INSTRUCTIONS>\n", "", "\n</INSTRUCTIONS>", "").Replace(body)
		out = append(out, strings.Join(strings.Fields(body), " "))
	}
	return out
}

// checkRules fails the test unless the last request of m tells want of the
// rules, in so many messages.
func checkRules(t *testing.T, m *modeltest.Model, top, when string, want ...string) {
	t.Helper()
	ps := m.Prompts()
	if got := toldRules(ps[len(ps)-1], top); !slices.Equal(got, want) {
		t.Errorf("%s: told\n  %s\nwant\n  %s", when, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const (
	shopRules = "for /shop 用中文回答。 --- project-doc --- 测试跑 make check。"
	apiRules  = "for /shop/api 用中文回答。 --- project-doc --- 测试跑 make check。 gen/ 是生成的。"
)

// TestAgentsMD: the rules come after the instructions, before the environment
// and the user's first words, and not again while nothing changes. A program
// that does not ask for them sends none.
func TestAgentsMD(t *testing.T) {
	top := twoProjects(t)
	m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。"))
	cfg := withRules(m, top, "shop/api")
	cfg.Environment = &kcodex.Environment{NoTime: true}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	say(t, s, "在吗")
	checkRules(t, m, top, "the first turn", apiRules)
	in := m.Prompts()[0].Input
	if len(in) != 4 || in[0].Role != "developer" || !strings.HasPrefix(in[1].Content[0].Text, "# AGENTS.md") ||
		!strings.HasPrefix(in[2].Content[0].Text, "<environment_context>") || in[3].Content[0].Text != "在吗" {
		t.Errorf("the first request is %+v", in)
	}
	say(t, s, "还在吗")
	checkRules(t, m, top, "the next", apiRules)

	m = modeltest.New(t, modeltest.Answer("在。"))
	cfg = withRules(m, top, "shop/api")
	cfg.AgentsMD = nil
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	quiet := a.Start(t.Context())
	defer quiet.Close()
	say(t, quiet, "在吗")
	checkRules(t, m, top, "not asked for")
}
