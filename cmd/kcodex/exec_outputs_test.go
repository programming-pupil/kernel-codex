//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/wash"
)

// counts is a model that has a command count to 20,000 when it is asked to, and
// reads line 15,000 out of the file it was told of when it is asked for that. It
// says how what it got ends.
func counts(t *testing.T) *modeltest.Model {
	return modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		last := p.Input[len(p.Input)-1]
		if last.IsToolOutput() {
			return modeltest.Answer("最后是 " + last.Output[strings.LastIndex(strings.TrimSpace(last.Output), "\n")+1:])
		}
		if last.Content[0].Text == "数" {
			return modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"seq 1 20000"}`))
		}
		path := ""
		for _, it := range p.Input {
			if m := inFile.FindStringSubmatch(it.Output); it.IsToolOutput() && m != nil {
				path = m[1]
			}
		}
		if last.Content[0].Text == "找 15000" {
			return modeltest.Calls(modeltest.Call("c2", "read_file", `{"path":"`+path+`","find":"15000"}`))
		}
		return modeltest.Calls(modeltest.Call("c2", "exec_command", `{"cmd":"sed -n 15000p `+path+`"}`))
	})
}

var inFile = regexp.MustCompile(` is in (/\S+\.txt)`)

// execSays runs kcodex exec with args, and returns what it printed.
func execSays(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(append([]string{"exec"}, args...), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	return stderr.String()
}

// TestExecSavesOutputs: a long output is in a file only its owner can read, the
// run says where, and kcodex sessions delete removes it with the session.
func TestExecSavesOutputs(t *testing.T) {
	home := configHome(t, "", "")
	useModel(t, counts(t))
	workDir(t)
	out := execSays(t, "-yolo", "数")
	m := inFile.FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, " tokens (20,000 lines in all); all of it is in "+m[1]+"\n") {
		t.Fatalf("%s", out)
	}
	id := filepath.Base(filepath.Dir(m[1]))
	if meta, err := rollout.ReadMeta(forkFile(t, home, id)); err != nil || len(meta.OutputFolders()) != 1 || meta.OutputFolders()[0] != filepath.Dir(m[1]) {
		t.Errorf("the session's first line: %+v, %v", meta, err)
	}
	for path, want := range map[string]os.FileMode{m[1]: 0o600, filepath.Dir(m[1]): 0o700, filepath.Join(home, spill.SubDir): 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info.Mode(), err)
		}
	}
	if b, err := os.ReadFile(m[1]); err != nil || len(b) != 108_894 {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	if out := execSays(t, "resume", "-yolo", id, "第 15000 行"); !strings.Contains(out, "\n最后是 15000\n") {
		t.Errorf("%s", out)
	}
	// A fork that is not kept reads it as well, and leaves it.
	if out := execSays(t, "fork", "-ephemeral", "-yolo", id, "第 15000 行"); !strings.Contains(out, "\n最后是 15000\n") {
		t.Errorf("%s", out)
	}
	if out := execSays(t, "fork", "-ephemeral", id, "找 15000"); !strings.Contains(out, "\n15000: 15000\n") {
		t.Errorf("%s", out)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"sessions", "delete", "-force", id}, &stdout, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	if es, err := os.ReadDir(filepath.Join(home, spill.SubDir)); err != nil || len(es) != 0 {
		t.Errorf("%v, %v", es, err)
	}
}

// TestExecForkOfAnOldSession: one that was started when nothing was saved, and
// resumed since, says nothing of a folder in its first line; a fork that is not
// kept reads what it saved all the same.
func TestExecForkOfAnOldSession(t *testing.T) {
	configHome(t, "", "")
	useModel(t, counts(t))
	workDir(t)
	out := execSays(t, "-disable", "saved_outputs", "-yolo", "数")
	_, after, _ := strings.Cut(out, "\nsession id: ")
	id, _, _ := strings.Cut(after, "\n")
	if out := execSays(t, "resume", "-yolo", id, "数"); !inFile.MatchString(out) {
		t.Fatalf("%s", out)
	}
	if out := execSays(t, "fork", "-ephemeral", id, "找 15000"); !strings.Contains(out, "\n15000: 15000\n") {
		t.Errorf("%s", out)
	}
}

// TestExecSavesNothing: not with the feature off; and an ephemeral run leaves
// nothing, in the home or elsewhere. Where nothing can be written, the turn goes
// on, and the run says why.
func TestExecSavesNothing(t *testing.T) {
	const yes, no = "; all of it is in ", " tokens (20,000 lines in all)\n"
	for _, tt := range []struct {
		name string
		args []string
		file bool // there is a file where the folder would be
		want string
	}{
		{"off", []string{"-disable", "saved_outputs"}, false, no},
		{"ephemeral", []string{"-ephemeral"}, false, yes},
		{"no folder", nil, true, "; it could not be saved: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := configHome(t, "", "")
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			useModel(t, counts(t))
			workDir(t)
			dir := filepath.Join(home, spill.SubDir)
			if tt.file {
				if err := os.WriteFile(dir, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if out := execSays(t, append(tt.args, "-yolo", "数")...); !strings.Contains(out, tt.want) {
				t.Errorf("%s", out)
			}
			if es, _ := os.ReadDir(dir); len(es) != 0 {
				t.Errorf("%v in the home", es)
			}
			if es, _ := filepath.Glob(filepath.Join(tmp, "kcodex-*")); len(es) != 0 {
				t.Errorf("%v elsewhere", es)
			}
		})
	}
}

// TestExecPrinterSaved: what the run says of the file, or of why there is none.
func TestExecPrinterSaved(t *testing.T) {
	for _, tt := range []struct {
		cut  codexapi.Cut
		want string
	}{
		{codexapi.Cut{Of: 5000, Read: 1000, Lines: 180, File: "/k/1.txt"}, " (180 lines in all); all of it is in /k/1.txt\n"},
		{codexapi.Cut{Of: 5000, Read: 1000, File: "/k/1.txt", NotSaved: "no more than 64 MiB of an output is saved"},
			"5,000 tokens; only the start is in /k/1.txt: no more than 64 MiB of an output is saved\n"},
		{codexapi.Cut{Of: 5000, Read: 1000, NotSaved: "no space left on device"}, "5,000 tokens; it could not be saved: no space left on device\n"},
	} {
		var buf bytes.Buffer
		p := &execPrinter{w: &buf}
		p.cut(engine.OutputCut{CallID: "c", Cut: tt.cut}, "")
		if !strings.HasSuffix(buf.String(), tt.want) {
			t.Errorf("%s, want %s", buf.String(), tt.want)
		}
	}
}

// TestExecWashes: the model reads the progress as it was last drawn, and lines
// that are the same once, unless the feature washed_outputs is off. What the run
// saves is what the command wrote.
func TestExecWashes(t *testing.T) {
	const command = `i=0; while [ $i -lt 90 ]; do printf '\r%d of 90' $i; i=$((i+1)); done; echo; i=0; while [ $i -lt 6000 ]; do echo refused; i=$((i+1)); done; seq 1 20000`
	b, _ := json.Marshal(map[string]any{"cmd": command, "yield_time_ms": 30000})
	for _, off := range []bool{false, true} {
		configHome(t, "", "")
		read := ""
		useModel(t, modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
			if last := p.Input[len(p.Input)-1]; last.IsToolOutput() {
				read = last.Output
				return modeltest.Answer("好。")
			}
			return modeltest.Calls(modeltest.Call("c1", "exec_command", string(b)))
		}))
		workDir(t)
		args := []string{"-yolo", "跑"}
		if off {
			args = append([]string{"-disable", "washed_outputs"}, args...)
		}
		out := execSays(t, args...)
		start, say := "\n89 of 90\nrefused\n"+wash.Note(1, 6000)+"1\n2\n", "all of it as it was written (26,001 lines, "
		if off {
			start, say = "\n\r0 of 90\r1 of 90\r2 of 90", "all of it (26,001 lines, "
		}
		if !strings.Contains(read, start) || !strings.Contains(strings.ToLower(read), say) {
			t.Errorf("off %v: the model reads\n%.600s\n…\n%s", off, read, read[max(0, len(read)-400):])
		}
		m := inFile.FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("off %v: %s", off, out)
		}
		if b, err := os.ReadFile(m[1]); err != nil || !strings.HasPrefix(string(b), "\r0 of 90\r1 of 90") || strings.Count(string(b), "refused\n") != 6000 {
			t.Errorf("off %v: %v, %d bytes in the file", off, err, len(b))
		}
	}
}
