package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
)

// indexRows are the rows of the index of the sessions in home.
func indexRows(t *testing.T, home string) []state.Row {
	t.Helper()
	x, _, err := state.Open(filepath.Join(home, rollout.SubDir))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := x.Rows()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestExecIndex: kcodex exec keeps an index of the sessions, read from
// their files; exec resume finds the session by it. Removed, it is built
// again; damaged, moved aside, with a warning, and built again: the same
// rows. -ephemeral leaves it alone. Lesson 42.
func TestExecIndex(t *testing.T) {
	home := configHome(t, "", "")
	useModel(t, modeltest.New(t,
		modeltest.Answer("记住了。"),
		modeltest.Answer("蓝色。"),
		modeltest.Answer("蓝色。"),
		modeltest.Answer("一次性的。"),
	))
	workDir(t)
	id, _ := execRun(t, "我喜欢蓝色，记住。")
	rows := indexRows(t, home)
	files := sessionFiles(t, home)
	if len(rows) != 1 || len(files) != 1 || rows[0].ID != id || rows[0].Title != "我喜欢蓝色，记住。" ||
		rows[0].Offset != fileSize(t, files[0]) {
		t.Fatalf("rows %+v; want one, of session %s, all of its file read", rows, id)
	}

	if err := os.Remove(state.Path(filepath.Join(home, rollout.SubDir))); err != nil {
		t.Fatal(err)
	}
	if got, _ := execRun(t, "resume", "-last", "我喜欢什么颜色？"); got != id {
		t.Errorf("-last with the index removed: session %s, want %s", got, id)
	}
	before := indexRows(t, home)

	index := state.Path(filepath.Join(home, rollout.SubDir))
	if err := os.WriteFile(index, []byte(`{"threads":[{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "resume", id, "再说一遍？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("resume with the index damaged: exit %d, stderr %s", code, stderr.String())
	}
	backups, _ := filepath.Glob(filepath.Join(home, state.BackupSubDir, "*", state.FileName))
	// The warning's path may be the home's own: /private/var/..., on macOS.
	if len(backups) != 1 || !strings.Contains(stderr.String(), "the index of the sessions could not be read: moved it to ") ||
		!strings.Contains(stderr.String(), filepath.Join(state.BackupSubDir, filepath.Base(filepath.Dir(backups[0])), state.FileName)+", built it again") {
		t.Fatalf("backups %q, stderr:\n%s\nwant the damaged index moved aside, and a warning", backups, stderr.String())
	}
	if b, _ := os.ReadFile(backups[0]); string(b) != `{"threads":[{"id":` {
		t.Errorf("the backup holds %q, want the damaged index as it was", b)
	}
	after := indexRows(t, home)
	if len(before) != 1 || len(after) != 1 || after[0].ID != before[0].ID || after[0].Title != before[0].Title ||
		after[0].Offset <= before[0].Offset || after[0].Offset != fileSize(t, files[0]) {
		t.Errorf("rows built again %+v; before %+v: want the same session, read to the end of its file", after, before)
	}

	b, _ := os.ReadFile(index)
	stderr.Reset()
	if code := run([]string{"exec", "-ephemeral", "随便问问"}, &stdout, &stderr); code != 0 {
		t.Fatalf("-ephemeral: exit %d, stderr %s", code, stderr.String())
	}
	if b2, _ := os.ReadFile(index); !bytes.Equal(b, b2) {
		t.Errorf("-ephemeral changed the index")
	}
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}
