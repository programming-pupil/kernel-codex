package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestExecCompress: with local_thread_store_compression on, exec
// compresses the sessions not written to for a week, and says the
// feature is under development; off, as by default, it leaves them.
// exec resume goes on with a compressed session: its file is put back.
// Lesson 43.
func TestExecCompress(t *testing.T) {
	home := configHome(t, "", "")
	m := modeltest.New(t,
		modeltest.Answer("记住了。"),
		modeltest.Answer("好。"),
		modeltest.Answer("好。"),
		modeltest.Answer("蓝色。"),
	)
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "我喜欢蓝色，记住。")
	files := sessionFiles(t, home)
	if len(files) != 1 {
		t.Fatalf("files %q, want one", files)
	}
	cold := files[0]
	week := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(cold, week, week); err != nil {
		t.Fatal(err)
	}

	execRun(t, "另一件事。")
	if _, err := os.Stat(cold); err != nil {
		t.Fatalf("compressed with the feature off: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-enable", "local_thread_store_compression", "又一件事。"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "under-development features enabled: local_thread_store_compression") {
		t.Errorf("no warning that the feature is under development:\n%s", stderr.String())
	}
	if _, err := os.Stat(cold); err == nil {
		t.Fatal("the cold session's .jsonl is still there")
	}
	if _, err := os.Stat(cold + rollout.CompressedExt); err != nil {
		t.Fatal(err)
	}
	if got := len(sessionFiles(t, home)); got != 2 {
		t.Errorf("%d .jsonl files, want the two written today", got)
	}

	if got, _ := execRun(t, "resume", id, "我喜欢什么颜色？"); got != id {
		t.Fatalf("resume: session %s, want %s", got, id)
	}
	if got := modeltest.Snapshot(m.Prompts()[3:]); !strings.Contains(got, "我喜欢蓝色，记住。") {
		t.Errorf("the resumed turn's request does not carry the first turn:\n%s", got)
	}
	if lastTurn(t, cold) == "" {
		t.Error("the file put back has no last turn")
	}
	if _, err := os.Stat(cold + rollout.CompressedExt); err == nil {
		t.Error("the .gz is still there")
	}
}
