package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// sessionFiles are the files of the sessions in the kcodex home.
func sessionFiles(t *testing.T, home string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(home, rollout.SubDir, "*", "*", "*", "rollout-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// readLines reads a session's file, each line whole: a line cut short, or
// a last line with no newline, fails the test.
func readLines(t *testing.T, path string) []rollout.Line {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(b, []byte("\n")) {
		t.Fatalf("the file does not end with a newline:\n%s", b)
	}
	var out []rollout.Line
	for _, s := range strings.SplitAfter(strings.TrimSuffix(string(b), "\n"), "\n") {
		var l rollout.Line
		if err := json.Unmarshal([]byte(s), &l); err != nil {
			t.Fatalf("a line that is not JSON: %q", s)
		}
		out = append(out, l)
	}
	return out
}

// sessionID is the id the header of exec gives.
var sessionID = regexp.MustCompile(`session id: (\S+)\n`)

// TestExecRollout: kcodex exec writes the run down in the kcodex home, in
// a file named with the session id the header gives; its first line says
// who ran it, where, against which provider; its last, that the turn is
// complete. -ephemeral writes nothing.
func TestExecRollout(t *testing.T) {
	home := configHome(t, "", "")
	useModel(t, modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我先看看 go.mod。"), modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("要求 Go 1.25。"),
		modeltest.Answer("要求 Go 1.25。"),
	))
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "要求哪个 Go 版本？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	m := sessionID.FindStringSubmatch(stderr.String())
	if m == nil {
		t.Fatalf("no session id in the header:\n%s", stderr.String())
	}
	files := sessionFiles(t, home)
	if len(files) != 1 || !strings.HasSuffix(files[0], "-"+m[1]+".jsonl") {
		t.Fatalf("files = %q, want one, named with %s", files, m[1])
	}
	lines := readLines(t, files[0])
	var meta rollout.SessionMeta
	if err := json.Unmarshal(lines[0].Payload, &meta); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if lines[0].Type != rollout.SessionMetaLine || meta.ID != m[1] || meta.Originator != "kcodex" ||
		meta.Source != "exec" || meta.ModelProvider != "openai" || meta.Cwd != wd || meta.CLIVersion != version {
		t.Errorf("first line: %s %+v", lines[0].Type, meta)
	}
	last := lines[len(lines)-1]
	if want := `{"type":"task_complete","turn_id":"1","last_agent_message":"要求 Go 1.25。"}`; string(last.Payload) != want {
		t.Errorf("last line = %s, want %s", last.Payload, want)
	}

	stderr.Reset()
	if code := run([]string{"exec", "-ephemeral", "要求哪个 Go 版本？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("-ephemeral: exit code = %d, stderr: %s", code, stderr.String())
	}
	if files := sessionFiles(t, home); len(files) != 1 {
		t.Errorf("-ephemeral: %d files, want the first run's alone", len(files))
	}
}

// TestExecProcessKilled: kcodex exec killed halfway, as kill -9 kills it:
// nothing gets the chance to close or flush. The file it leaves has every
// step of the turn up to the request it was killed in, each line whole,
// and no end of the turn.
func TestExecProcessKilled(t *testing.T) {
	g := modeltest.NewGate()
	api := apitest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我先看看 go.mod。"), modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("要求 Go 1.25。").Hold(0, g), // never opened: the answer never comes
	)
	cmd, home := kcodexAt(t, api.URL(), "exec", "要求哪个 Go 版本？")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	g.Wait(t) // the second request is out: the tool's output went with it
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	files := sessionFiles(t, home)
	if len(files) != 1 {
		t.Fatalf("%d files, want 1; stderr:\n%s", len(files), stderr.String())
	}
	var got []string
	for _, l := range readLines(t, files[0]) {
		var p struct {
			Type   string `json:"type"`
			Role   string `json:"role"`
			CallID string `json:"call_id"`
		}
		_ = json.Unmarshal(l.Payload, &p)
		got = append(got, strings.TrimSpace(l.Type+" "+p.Type+" "+p.Role+" "+p.CallID))
	}
	want := []string{
		"session_meta",
		"response_item message developer",
		"event_msg task_started",
		"turn_context",
		"response_item additional_tools developer", // Lesson 85
		"response_item message user",
		"response_item message assistant",
		"response_item function_call  call_1",
		"token_usage_record", // Lesson 89
		"response_item function_call_output  call_1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the file kill -9 left:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// kcodexAt is the test binary set up to run as kcodex with args, in a
// fresh working directory, with a kcodex home of its own whose config
// sends requests to baseURL, and has no word said of where it works; and
// that home.
func kcodexAt(t *testing.T, baseURL string, args ...string) (*exec.Cmd, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("include_environment_context = false\ninclude_permissions_instructions = false\nopenai_base_url = \""+baseURL+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KCODEX_TEST_MAIN=1", "KCODEX_HOME="+home, "OPENAI_API_KEY=test-key", "NO_COLOR=1")
	return cmd, home
}
