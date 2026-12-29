package kcodex_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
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

const (
	replaced = "These AGENTS.md instructions replace all previously provided AGENTS.md instructions. "
	noLonger = "The previously provided AGENTS.md instructions no longer apply."
)

// atOnce is a tool that changes files under top while a turn runs, as an
// editor beside kcodex would.
func atOnce(t *testing.T, top string, files map[string]string) kcodex.Tool {
	spec := kcodex.FunctionTool("edit", "Edit.", json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`))
	return kcodex.NewTool(spec, func(context.Context, struct{}) (string, error) {
		write(t, top, files)
		return "ok", nil
	})
}

// TestAgentsMDChanges: other rules are told once, all of them, with a word on
// those before: in another directory, in another project; the user's own in
// the middle of a turn, before the next request. A project's file changed
// while the session works there is not told: the next session is. What was
// told stays, and each request begins with the one before it.
func TestAgentsMDChanges(t *testing.T) {
	top := twoProjects(t)
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Calls(modeltest.Call("c1", "edit", "{}")),
		modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))
	cfg := withRules(m, top, "shop")
	cfg.Tools = []kcodex.Tool{atOnce(t, top, map[string]string{"home/AGENTS.md": "用中文回答，短一点。", "shop/api/AGENTS.md": "改过了。"})}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	move := func(dir string) {
		t.Helper()
		if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Cwd: kcodex.Value(filepath.Join(top, dir))}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{shopRules}
	say(t, s, "一")
	checkRules(t, m, top, "at first", want...)

	move("shop/api")
	say(t, s, "二")
	want = append(want, strings.Replace(apiRules, "用", replaced+"用", 1))
	checkRules(t, m, top, "a folder further down", want...)

	say(t, s, "三")
	want = append(want, "for /shop/api "+replaced+"用中文回答，短一点。 --- project-doc --- 测试跑 make check。 gen/ 是生成的。")
	checkRules(t, m, top, "the user's own changed in the turn, and the project's", want...)
	in := m.Prompts()[3].Input
	if last := in[len(in)-1]; last.Role != "user" || !strings.HasPrefix(last.Content[0].Text, "# AGENTS.md") {
		t.Errorf("they are not the last the next request tells: %+v", last)
	}

	move("blog")
	say(t, s, "四")
	want = append(want, replaced+"用中文回答，短一点。")
	checkRules(t, m, top, "a project without rules", want...)

	write(t, top, map[string]string{"home/AGENTS.md": ""})
	say(t, s, "五")
	want = append(want, noLonger)
	checkRules(t, m, top, "no rules at all", want...)

	move("shop/api")
	say(t, s, "六")
	want = append(want, "for /shop/api 测试跑 make check。 改过了。")
	checkRules(t, m, top, "back", want...)
	if files := s.AgentsMD(); len(files) != 2 || files[1].Path != filepath.Join(top, "shop/api/AGENTS.md") || files[1].Kept != files[1].Size {
		t.Errorf("the files are %+v", files)
	}

	ps := m.Prompts()
	for i := 1; i < len(ps); i++ {
		if n := len(ps[i-1].Input); !reflect.DeepEqual(ps[i].Input[:n], ps[i-1].Input) {
			t.Errorf("request %d does not begin with request %d", i+1, i)
		}
	}
}

// TestAgentsMDWarns: a file there is no room for is told to the user, once.
func TestAgentsMDWarns(t *testing.T) {
	top := twoProjects(t)
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
	cfg := withRules(m, top, "shop")
	cfg.AgentsMD.MaxBytes = 8
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	var warnings []string
	for _, words := range []string{"一", "二"} {
		if _, err := s.Run(t.Context(), words, func(ev kcodex.Event) {
			if w, ok := ev.(kcodex.Warning); ok {
				warnings = append(warnings, w.Message)
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "Loaded only 0 of 24 bytes from "+filepath.Join(top, "shop/AGENTS.md")) {
		t.Errorf("the warnings are %q", warnings)
	}
}

// TestAgentsMDNotSaid: the rules come first in a session, and are not what the
// user said first: not its title, nothing a search finds.
func TestAgentsMDNotSaid(t *testing.T) {
	top := twoProjects(t)
	cfg := withRules(modeltest.New(t, modeltest.Answer("好。")), top, "shop")
	cfg.Store = threadstore.NewMemory(nil)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	say(t, s, "做一张桌子")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	page, err := a.List(threadstore.ListParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Preview != "做一张桌子" {
		t.Errorf("the sessions are %+v", page.Items)
	}
	for term, want := range map[string]int{"桌子": 1, "make": 0} {
		if hits, err := a.Search(threadstore.SearchParams{Term: term}); err != nil || len(hits.Items) != want {
			t.Errorf("%q is in %d sessions, want %d (%v)", term, len(hits.Items), want, err)
		}
	}
}
