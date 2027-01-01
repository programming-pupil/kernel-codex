package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// ruleFile writes a file of rules in dir.
func ruleFile(t *testing.T, dir, name, text string) {
	t.Helper()
	dir = filepath.Join(dir, "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ruledHome is configHome, with the machine's folder, etc, apart from the user's.
func ruledHome(t *testing.T, config string) (home string) {
	t.Helper()
	home = configHome(t, config, "")
	systemConfigFile = filepath.Join(home, "etc", "config.toml") // configHome puts it back
	if err := os.Mkdir(filepath.Dir(systemConfigFile), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

// ruled has kcodex exec run where the user and the project have rules, and the model write
// cmd. It returns what the terminal shows, what the model reads of it, and the files that are
// in the directory then, and were not before.
func ruled(t *testing.T, admin, user, project, cmd string, args ...string) (screen, read string, made []string) {
	t.Helper()
	m := modeltest.New(t, modeltest.Items(shellCall("call_1", cmd, "")), modeltest.Answer("好了。"))
	useModel(t, m)
	workDir(t)
	home := ruledHome(t, "")
	if admin != "" {
		if err := os.WriteFile(filepath.Join(home, "etc", "requirements.toml"), []byte(admin), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if user != "" {
		ruleFile(t, home, "default.rules", user)
	}
	if project != "" {
		ruleFile(t, ".kcodex", "shop.rules", project)
	}
	before := map[string]bool{}
	for _, f := range files(t) {
		before[f] = true
	}
	var stderr bytes.Buffer
	if code := run(append(append([]string{"exec", "-color", "never"}, args...), "做吧"), io.Discard, &stderr); code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
	for _, f := range files(t) {
		if !before[f] {
			made = append(made, f)
		}
	}
	for _, p := range m.Prompts() {
		for _, it := range p.Input {
			if it.IsToolOutput() {
				read = it.Output
			}
		}
	}
	return stderr.String(), read, made
}

func files(t *testing.T) (names []string) {
	t.Helper()
	all, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		names = append(names, e.Name())
	}
	return names
}

// TestExecRules: whose rules hold is in the header, and they do: one that allows needs nobody,
// one that forbids holds with -yolo too, and what a project says counts once it is trusted.
func TestExecRules(t *testing.T) {
	const allow, forbid = `prefix_rule(["touch"])`, `prefix_rule(["touch"], "forbidden", justification = "make new files with apply_patch")`
	const admin = "[rules]\nprefix_rules = [{ pattern = [{ token = \"touch\" }], decision = \"forbidden\" }]\n"
	for _, tt := range []struct {
		name                 string
		admin, user, project string
		args                 []string
		runs                 bool
		header, read         string
	}{
		{"no rules", "", "", "", nil, false, "", "and nobody is here to give it, so it did not run."},
		{"the user's", "", allow, "", nil, true, "1 in HOME/rules/default.rules", ""},
		{"the project's", "", "", allow, nil, false, ".kcodex/rules/shop.rules left out (the project is not trusted)", "and nobody is here to give it, so it did not run."},
		{"the trusted project's", "", "", allow, []string{"-trust"}, true, "1 in .kcodex/rules/shop.rules", ""},
		{"the stricter of two", "", allow, forbid, []string{"-trust"}, false, "1 in HOME/rules/default.rules, 1 in .kcodex/rules/shop.rules",
			"A rule forbids \"touch\", whoever asks for it. This command did not run. The rule's reason: make new files with apply_patch"},
		{"the admin's", admin, allow, "", nil, false, "1 in HOME/rules/default.rules, 1 in HOME/etc/requirements.toml", "A rule forbids \"touch\", whoever asks for it. This command did not run."},
		{"-yolo", "", forbid, "", []string{"-yolo"}, false, "1 in HOME/rules/default.rules", "A rule forbids \"touch\""},
		{"-yolo and no rule about it", "", `prefix_rule(["git", "push"], "forbidden")`, "", []string{"-yolo"}, true, "1 in HOME/rules/default.rules", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			screen, read, made := ruled(t, tt.admin, tt.user, tt.project, "touch x.txt", tt.args...)
			if got := strings.Join(made, " ") == "x.txt"; got != tt.runs {
				t.Errorf("it ran: %v, want %v\n%s", got, tt.runs, screen)
			}
			home := os.Getenv("KCODEX_HOME")
			real, err := filepath.EvalSymlinks(home)
			if err != nil {
				t.Fatal(err)
			}
			_, rest, _ := strings.Cut(screen, "\ncommand rules: ")
			header, _, _ := strings.Cut(rest, "\n")
			if got := strings.NewReplacer(real, "HOME", home, "HOME").Replace(header); got != tt.header {
				t.Errorf("the header says %q, want %q", got, tt.header)
			}
			if !strings.Contains(read, tt.read) {
				t.Errorf("the model reads %q, want %q in it", read, tt.read)
			}
		})
	}
}

// TestExecRulesWrong: kcodex does not start with rules it cannot read, and says where.
func TestExecRulesWrong(t *testing.T) {
	workDir(t)
	home := ruledHome(t, "")
	ruleFile(t, home, "default.rules", "prefix_rule([\"git\", \"push\"], \"forbid\")\n")
	for _, args := range [][]string{{"exec", "做吧"}, {"debug", "asked", "git push"}, {"debug", "tools"}} {
		if code, _, errs := runKcodex(t, args...); code != 1 || !strings.Contains(errs, "default.rules:1:12: ") || !strings.Contains(errs, `"forbid"`) {
			t.Errorf("%v: exit %d\n%s", args, code, errs)
		}
	}
	ruleFile(t, home, "default.rules", "network_rule(host = \"api.shop.test\", protocol = \"https\", decision = \"allow\")\n")
	if code, _, errs := runKcodex(t, "debug", "asked", "ls"); code == 1 || !strings.Contains(errs, "warning: ") || !strings.Contains(errs, "network_rule") {
		t.Errorf("exit %d\n%s", code, errs)
	}
}

// TestRulesTold: the model is told the rules, and debug prompt-input shows which, and from where.
func TestRulesTold(t *testing.T) {
	workDir(t)
	home := ruledHome(t, "approval_policy = \"never\"\n")
	ruleFile(t, home, "default.rules", `prefix_rule(["git", "push"], "forbidden", justification = "the user pushes")`)
	ruleFile(t, ".kcodex", "shop.rules", `prefix_rule(["touch"])`)
	code, out, errs := runKcodex(t, "debug", "prompt-input", "-blocks", "在吗")
	if code != 0 {
		t.Fatal(errs)
	}
	for _, want := range []string{` is "git push" (the user pushes). Do not`, "    | 1 rule, ", "/rules/default.rules\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "shop.rules") || strings.Contains(out, `"touch"`) {
		t.Errorf("the project is not trusted:\n%s", out)
	}
}

// TestRuledHands: where nobody can be asked, a rule that allows something gives the model a
// shell for it, also if the commands that only look have none.
func TestRuledHands(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好了。"))
	useModel(t, m)
	workDir(t)
	home := ruledHome(t, "[features]\nread_only_commands = false\n")
	ruleFile(t, home, "default.rules", `prefix_rule(["make", "test"])`)
	_, _, errs := runKcodex(t, "exec", "-color", "never", "做吧")
	if !strings.Contains(errs, "approvals: nobody is asked: a command runs if a rule allows it, and no other\n") {
		t.Error(errs)
	}
	has := func(name string) bool {
		for _, t := range m.Prompts()[0].Tools {
			if t.Name == name {
				return true
			}
		}
		return false
	}
	if !has("exec_command") || has("apply_patch") {
		t.Errorf("exec_command %v, apply_patch %v", has("exec_command"), has("apply_patch"))
	}
}
