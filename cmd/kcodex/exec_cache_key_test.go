package main

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecCacheKey: what exec sends goes under the session's id, resumed
// too; a fork's under its own, and an ephemeral fork's under that of the
// session forked: nobody will see its id again, and the history is in the
// server's cache. Lesson 77.
func TestExecCacheKey(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	useModel(t, m)
	workDir(t)
	src, _ := execRun(t, "一")
	execRun(t, "resume", src, "二")
	fork, _ := execRun(t, "fork", src, "三")
	execRun(t, "fork", "-ephemeral", src, "四")
	if got, want := m.CacheKeys(), []string{src, src, fork, src}; !slices.Equal(got, want) {
		t.Errorf("the keys are %q, want %q", got, want)
	}
}
