// Package plugins holds two programs that write a line into kcodex's screen,
// as an example of how to (package pluginhost says what they are to say).
package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/internal/gittest"
)

// asked starts the plugin file with args, asks it all of asks, and returns
// what it says.
func asked(t *testing.T, file string, args []string, asks ...string) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	cmd := exec.Command(python, append([]string{file}, args...)...)
	cmd.Stdin = strings.NewReader(strings.Join(asks, "\n") + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got, ok := strings.CutPrefix(string(out), `{"type": "ready", "protocol": 1}`+"\n")
	if !ok {
		t.Fatalf("it does not say first that it is ready:\n%s", out)
	}
	return got
}

func TestCost(t *testing.T) {
	got := asked(t, "cost.py", []string{"2", "0.2", "8"},
		`{"type":"ask","id":1,"state":{"cwd":"/","requests":0,"seconds":0,"input_tokens":0,"cached_tokens":0,"output_tokens":0}}`,
		`{"type":"ask","id":2,"state":{"cwd":"/","requests":2,"seconds":7.4,"input_tokens":1000,"cached_tokens":400,"output_tokens":100}}`)
	want := `{"type": "line", "id": 1, "text": ""}` + "\n" + `{"type": "line", "id": 2, "text": "2 requests, 7s, $0.0021"}` + "\n"
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestGitLine(t *testing.T) {
	repo, plain := t.TempDir(), t.TempDir()
	gittest.Run(t, repo, "init", "-q", "-b", "main")
	gittest.Commit(t, repo)
	ask := func(dir string) string {
		return asked(t, "git_line.py", nil, `{"type":"ask","id":1,"state":{"cwd":"`+filepath.ToSlash(dir)+`"}}`)
	}
	for _, step := range []struct {
		dir, does, want string
	}{
		{plain, "", ""},
		{repo, "", "main"},
		{repo, "a.txt", "main, 1 not committed"},
		{repo, "b.txt", "main, 2 not committed"},
	} {
		if step.does != "" {
			if err := os.WriteFile(filepath.Join(repo, step.does), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := ask(step.dir), `{"type": "line", "id": 1, "text": "`+step.want+`"}`+"\n"; got != want {
			t.Errorf("after %q: got %swant %s", step.does, got, want)
		}
	}
}
