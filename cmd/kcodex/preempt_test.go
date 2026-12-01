package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestDebugPreemptTimes is Lesson 14's experiment, in two runs of debug
// preempt. The model thinks for 200ms, then writes a long answer that is
// whole at 2s; the user steers in a short question at 500ms. With instant
// interrupt on, the turn drops the long answer at 500ms and sends the
// next request at once, keeping the reasoning that came; off, the steer
// waits for the long answer. Run with -v to see each timeline.
func TestDebugPreemptTimes(t *testing.T) {
	ms := time.Millisecond
	for _, tt := range []struct {
		instant bool
		want    time.Duration // when the answer is in: the next request, then 50ms for its answer
		line    string
	}{
		{true, (500 + 50) * ms, "reply 1 preempted: kept 1 item, dropped the rest"},
		{false, (2000 + 50) * ms, "reply 1 whole: 2 items"},
	} {
		t.Run(map[bool]string{true: "on", false: "off"}[tt.instant], func(t *testing.T) {
			useModel(t, &timed{replies: [][]at{{
				{0, codexapi.Created{ResponseID: "resp_1"}},
				{200 * ms, codexapi.OutputItemDone{Item: codexapi.Item{Type: "reasoning", ID: "rs_1"}}},
				{2000 * ms, codexapi.OutputItemDone{Item: modeltest.Message("final_answer", "goroutine 是 Go 运行时调度的轻量线程……（600 字）")}},
				{2000 * ms, codexapi.Completed{ResponseID: "resp_1"}},
			}, {
				{50 * ms, codexapi.OutputItemDone{Item: modeltest.Message("final_answer", "goroutine 是 Go 的轻量线程。")}},
				{50 * ms, codexapi.Completed{ResponseID: "resp_2"}},
			}}})
			workDir(t)
			args := []string{"debug", "preempt", "-after", "500ms", "-instant=" + map[bool]string{true: "true", false: "false"}[tt.instant],
				"用 600 字讲讲 goroutine。", "不用写了，一句话：goroutine 是什么？"}
			var stdout, stderr bytes.Buffer
			start := time.Now()
			if code := run(args, &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			took := time.Since(start)
			t.Logf("took %.2fs, want about %.2fs\n%s", took.Seconds(), tt.want.Seconds(), stdout.String())
			if took < tt.want-20*ms || took > tt.want+250*ms {
				t.Errorf("took %v, want about %v", took, tt.want)
			}
			for _, want := range []string{tt.line, `input user "不用写了，一句话：goroutine 是什么？"`, "answer: goroutine 是 Go 的轻量线程。"} {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("no %q in:\n%s", want, stdout.String())
				}
			}
		})
	}
}
