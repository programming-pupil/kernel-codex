package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// rulesHere makes a kcodex home with this config.toml and the user's own
// rules, and a project with rules, and goes to a folder of it that has its
// own. It returns the home and that folder.
func rulesHere(t *testing.T, toml string) (home, cwd string) {
	t.Helper()
	home = configHome(t, toml, "")
	top := t.TempDir()
	for path, text := range map[string]string{
		filepath.Join(home, "AGENTS.md"):    "用中文回答。\n",
		filepath.Join(top, ".git/HEAD"):     "ref: refs/heads/main\n",
		filepath.Join(top, "AGENTS.md"):     "测试跑 make check。\n",
		filepath.Join(top, "api/AGENTS.md"): "gen/ 是生成的。\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(top, "api"))
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if home, err = filepath.EvalSymlinks(home); err != nil { // as kcodex says it
		t.Fatal(err)
	}
	return home, cwd
}

// TestExecAgentsMD: kcodex exec tells the model the user's rules and the
// project's, before anything else it says of where it works; resumed at once,
// not again; the project's not where the config says so.
func TestExecAgentsMD(t *testing.T) {
	const (
		own  = "用中文回答。"
		both = own + "\n\n--- project-doc ---\n\n测试跑 make check。\n\ngen/ 是生成的。"
	)
	for _, tt := range []struct{ name, config, want string }{
		{"as it is", "", both},
		{"none of the project's", "project_doc_max_bytes = 0\n", own},
		{"a project not to trust", "[projects.\"ROOT\"]\ntrust_level = \"untrusted\"\n", own},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, cwd := rulesHere(t, "")
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("include_permissions_instructions = false\n"+strings.ReplaceAll(tt.config, "ROOT", filepath.Dir(cwd))), 0o666); err != nil {
				t.Fatal(err)
			}
			m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("在。") })
			useModel(t, m)
			id, _ := execRun(t, "在吗")
			in := inputOf(t, m.Prompts()[0])
			where := ""
			if tt.want == both {
				where = " for " + cwd
			}
			if got := in[len(in)-3]; got.Role != "user" || got.Content[0].Text != "# AGENTS.md instructions"+where+"\n\n<INSTRUCTIONS>\n"+tt.want+"\n</INSTRUCTIONS>" {
				t.Errorf("told, as %s:\n%s", got.Role, got.Content[0].Text)
			}
			execRun(t, "resume", id, "还在吗")
			if next := inputOf(t, m.Prompts()[1]); len(next) != len(in)+2 { // the answer, and the prompt
				t.Errorf("resumed, the input is %d items, after %d", len(next), len(in))
			}
		})
	}
}

// TestExecAgentsMDCut: the user is told that a file is cut off, and which key
// would help.
func TestExecAgentsMDCut(t *testing.T) {
	_, cwd := rulesHere(t, "project_doc_max_bytes = 30\n")
	useModel(t, modeltest.New(t, modeltest.Answer("在。")))
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "在吗"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if want := "warning: Loaded only 0 of 24 bytes from " + filepath.Join(filepath.Dir(cwd), "AGENTS.md") + ". Trim"; strings.Count(stderr.String(), want) != 1 {
		t.Errorf("stderr does not say %q once:\n%s", want, stderr.String())
	}
}

// TestPromptInputAgentsMD: debug prompt-input -blocks says which files the
// rules are from, and how much of each the model gets.
func TestPromptInputAgentsMD(t *testing.T) {
	home, cwd := rulesHere(t, "include_permissions_instructions = false\nproject_doc_max_bytes = 30\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-blocks", "你好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	q := regexp.QuoteMeta
	want := regexp.MustCompile(`(?s)\n02  user       kcodex: agents_md +\d+ bytes(?: +~\d+ tokens)?\n    \| user: # AGENTS\.md instructions for ` + q(cwd) + `\n.*?` +
		`\n    \|    19 bytes  ` + q(filepath.Join(home, "AGENTS.md")) + `\n    \|     0 bytes  ` + q(filepath.Join(filepath.Dir(cwd), "AGENTS.md")) + `  \(cut: the file has 24\)` +
		`\n    \|    21 bytes  ` + q(filepath.Join(cwd, "AGENTS.md")) + `\n\n03  user       kcodex: environment_context `)
	if !want.MatchString(stdout.String()) {
		t.Errorf("it prints\n%s", stdout.String())
	}
}

// TestDebugCompareAgentsMD: a trial has none of this computer's rules in it,
// but those of its file, before the environment; b may be without one of them.
func TestDebugCompareAgentsMD(t *testing.T) {
	rulesHere(t, "")
	made := "agents_md = \"- 提交说明用英文。\\n- 跑 npm test。\\n\"\n" + strings.Replace(compareTOML, "[a]", "[environment]\ncwd = \"/work/shop\"\n[a]", 1)
	if err := os.WriteFile("hi.toml", []byte(made), 0o666); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "compare", "-requests", "hi.toml"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	b, err := os.ReadFile("hi.replies/hi-b.request.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("make check")) || bytes.Contains(b, []byte("用中文回答。")) {
		t.Errorf("the request has the rules of this computer:\n%s", b)
	}
	rules := bytes.Index(b, []byte(`# AGENTS.md instructions for /work/shop\n\n\u003cINSTRUCTIONS\u003e\n- 提交说明用英文。\n- 跑 npm test。\n\u003c/`))
	if where := bytes.Index(b, []byte("environment_context")); rules < 0 || where < rules {
		t.Errorf("the rules of the file are at %d, the environment at %d:\n%s", rules, where, b)
	}
}
