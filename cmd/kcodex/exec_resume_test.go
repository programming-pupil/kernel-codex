package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// execRun runs kcodex exec in this process with args, and returns the
// session id its header gives, and the header's workdir. A code other
// than 0 fails the test.
func execRun(t *testing.T, args ...string) (id, workdir string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(append([]string{"exec"}, args...), &stdout, &stderr); code != 0 {
		t.Fatalf("exec %q: exit code = %d, stderr: %s", args, code, stderr.String())
	}
	m := sessionID.FindStringSubmatch(stderr.String())
	if m == nil {
		t.Fatalf("exec %q: no session id in the header:\n%s", args, stderr.String())
	}
	_, rest, _ := strings.Cut(stderr.String(), "workdir: ")
	return m[1], firstLine(rest)
}

// lastTurn is the turn the last line of a session's file ends.
func lastTurn(t *testing.T, path string) string {
	t.Helper()
	lines := readLines(t, path)
	for lines[len(lines)-1].Type == "token_usage_record" { // what a request cost, one stopped too: Lesson 89
		lines = lines[:len(lines)-1]
	}
	var p struct {
		Type   string `json:"type"`
		TurnID string `json:"turn_id"`
	}
	_ = json.Unmarshal(lines[len(lines)-1].Payload, &p)
	return p.Type + " " + p.TurnID
}

// TestExecResume: kcodex exec resume ID goes on with that session, in its
// file: the model reads the first turn, the turn is the second. -last
// picks the session that ran here last: none here, a new one starts;
// -all, the last wherever it ran, which runs where it ran.
func TestExecResume(t *testing.T) {
	home := configHome(t, "", "")
	m := modeltest.New(t,
		modeltest.Answer("记住了。"),
		modeltest.Answer("蓝色。"),
		modeltest.Answer("这里没聊过。"),
		modeltest.Answer("蓝色。"),
		modeltest.Answer("这里没聊过。"),
	)
	useModel(t, m)
	workDir(t)
	first, _ := execRun(t, "我喜欢蓝色，记住。")
	if got, _ := execRun(t, "resume", first, "我喜欢什么颜色？"); got != first {
		t.Errorf("resume %s: session %s", first, got)
	}
	files := sessionFiles(t, home)
	if len(files) != 1 || lastTurn(t, files[0]) != "task_complete 2" {
		t.Fatalf("files %q: want one, its second turn complete", files)
	}
	var said []string
	for _, it := range m.Prompts()[1].Input {
		if it.Type == "message" && it.Role != "developer" && !userinput.ByKcodex(it.Content) {
			said = append(said, it.Role+" "+it.Content[0].Text)
		}
	}
	if want := []string{"user 我喜欢蓝色，记住。", "assistant 记住了。", "user 我喜欢什么颜色？"}; !slices.Equal(said, want) {
		t.Errorf("the request after the resume says %q, want %q", said, want)
	}

	here, _ := os.Getwd()
	there := t.TempDir()
	t.Chdir(there)
	there, _ = os.Getwd()                                    // as the session has it: /private/var/..., on macOS
	elsewhere, _ := execRun(t, "resume", "-last", "上次聊了什么？") // none ran here
	if elsewhere == first || len(sessionFiles(t, home)) != 2 {
		t.Errorf("-last where none ran: session %s, %d files; want a new one", elsewhere, len(sessionFiles(t, home)))
	}
	t.Chdir(here)
	if got, _ := execRun(t, "resume", "-last", "我喜欢什么颜色？"); got != first {
		t.Errorf("-last here: session %s, want %s", got, first)
	}
	// The first session was written to last now; the other one, then.
	later := time.Now().Add(time.Hour)
	for _, f := range sessionFiles(t, home) {
		if strings.HasSuffix(f, elsewhere+".jsonl") {
			if err := os.Chtimes(f, later, later); err != nil {
				t.Fatal(err)
			}
			// And the index of the sessions knows, as when a kcodex
			// writes to it (Lesson 42).
			x, _, err := state.Open(filepath.Join(home, rollout.SubDir))
			if err == nil {
				err = x.Sync(f)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	got, workdir := execRun(t, "resume", "-last", "-all", "上次聊了什么？")
	if got != elsewhere || workdir != there {
		t.Errorf("-last -all: session %s in %s; want %s, the last written to, in %s, where it ran",
			got, workdir, elsewhere, there)
	}
}

// TestExecResumeUsage: what exec resume refuses, and how.
func TestExecResumeUsage(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t))
	workDir(t)
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"resume"}, 2, "give the session's id, or -last"},
		{[]string{"resume", "-ephemeral", "-last", "hi"}, 2, "-ephemeral"},
		{[]string{"resume", "-all", "019b4a2e-0000-7000-8000-000000000039", "hi"}, 2, "-all goes with -last"},
		{[]string{"-last", "hi"}, 2, "flag provided but not defined: -last"},
		{[]string{"resume", "my-session", "hi"}, 1, `"my-session" is no session id`},
		{[]string{"resume", "019b4a2e-0000-7000-8000-000000000039", "hi"}, 1,
			"no rollout found for thread id 019b4a2e-0000-7000-8000-000000000039"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"exec"}, c.args...), &stdout, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("exec %q: exit %d, stderr %q; want %d, saying %q", c.args, code, firstLine(stderr.String()), c.code, c.says)
		}
	}
}

// firstLine is s up to its first newline.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// TestExecResumeKilled: kcodex exec is killed, kill -9, while the reply
// that called read_file is still coming: its file ends with the call, no
// output. While it runs, exec resume of its session is refused at once:
// it writes the session. Once it is dead, the session resumes at once: no
// lock outlives its process. The model reads the call answered "aborted"
// (a fake that holds to the API's rule takes the request); the file is
// left as it was, and goes on.
func TestExecResumeKilled(t *testing.T) {
	g := modeltest.NewGate()
	reply := modeltest.Items(modeltest.Message("commentary", "我先看看 go.mod。"),
		modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`))
	api := apitest.New(t, reply.Hold(len(reply.Events)-1, g)) // held before it completes
	cmd, home := kcodexAt(t, api.URL(), "exec", "要求哪个 Go 版本？")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	g.Wait(t)
	path := waitForCall(t, home)
	id := rollout.IDFromPath(path)

	t.Setenv("KCODEX_HOME", home)
	saved := systemConfigFile
	systemConfigFile = filepath.Join(t.TempDir(), "system.toml")
	t.Cleanup(func() { systemConfigFile = saved })
	m := modeltest.New(t, modeltest.Answer("上次没读完 go.mod，要求 Go 1.25。"))
	useModel(t, m)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "resume", id, "接着来"}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "thread "+id+" already has an active writer") {
		t.Fatalf("resume while it runs: exit %d, stderr: %s", code, stderr.String())
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	before := len(readLines(t, path))
	stderr.Reset()
	if code := run([]string{"exec", "resume", id, "接着来"}, &stdout, &stderr); code != 0 {
		t.Fatalf("resume once it is dead: exit %d, stderr: %s", code, stderr.String())
	}
	in := m.Prompts()[0].Input
	if len(in) < 4 {
		t.Fatalf("the request after the resume has %d items: %+v", len(in), in)
	}
	var got []string
	for _, it := range in[len(in)-4:] {
		got = append(got, strings.TrimSpace(it.Type+" "+it.CallID+" "+it.Output))
	}
	want := []string{"message", "function_call call_1", "function_call_output call_1 aborted", "message"}
	if !slices.Equal(got, want) {
		t.Errorf("the request after the resume ends with %q, want %q", got, want)
	}
	lines := readLines(t, path)
	for _, l := range lines[before:] {
		var p codexapi.Item
		_ = json.Unmarshal(l.Payload, &p)
		if p.Type == "function_call_output" {
			t.Errorf("the file has an output written after the resume: %s", l.Payload)
		}
	}
	if lastTurn(t, path) != "task_complete 2" {
		t.Errorf("the file ends with %s, want task_complete 2", lines[len(lines)-1].Payload)
	}
}

// waitForCall waits for the file of the session in home to have the
// function call, and returns its path.
func waitForCall(t *testing.T, home string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if files := sessionFiles(t, home); len(files) == 1 {
			if b, _ := os.ReadFile(files[0]); bytes.Contains(b, []byte(`"type":"function_call"`)) {
				return files[0]
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the file never got the call")
	return ""
}
