package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestExecResumeByName: exec resume NAME goes on with the session named
// that (Lesson 44): of two, the one written to last; where neither ran,
// none, unless -all.
func TestExecResumeByName(t *testing.T) {
	home := configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"),
		modeltest.Answer("四。"), modeltest.Answer("五。"), modeltest.Answer("六。")))
	workDir(t)
	dir := filepath.Join(home, rollout.SubDir)
	name := func(id, n string) {
		t.Helper()
		if err := rollout.AppendName(dir, id, n, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := execRun(t, "第一个")
	b, _ := execRun(t, "第二个")
	name(a, "login fix")
	if got, _ := execRun(t, "resume", "login fix", "接着"); got != a {
		t.Errorf("resume by its name: session %s, want %s", got, a)
	}
	name(b, "login fix")
	execRun(t, "resume", b, "b 接着") // b, written to last
	if got, _ := execRun(t, "resume", "login fix", "再接着"); got != b {
		t.Errorf("resume by a name two have: session %s, want %s, written to last", got, b)
	}

	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	code := run([]string{"exec", "resume", "login fix", "这里呢"}, &stdout, &stderr)
	if want := `"login fix" is no session id, and no session that ran here (-all: anywhere) is named that`; code != 1 || !strings.Contains(stderr.String(), want) {
		t.Errorf("resume by name where none ran: exit %d, %q; want 1, saying %q", code, firstLine(stderr.String()), want)
	}
	if got, _ := execRun(t, "resume", "-all", "login fix", "哪里都行"); got != b {
		t.Errorf("-all: session %s, want %s", got, b)
	}
}
