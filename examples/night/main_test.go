package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestNight: the model sleeps through the night on the program's clock, the
// deployment goes on by the same clock, and the time it is told is that.
func TestNight(t *testing.T) {
	look := func(id string) modeltest.Reply { return modeltest.Calls(modeltest.Call(id, "deploy_status", "{}")) }
	sleep := func(id, ms string) modeltest.Reply {
		c := modeltest.Call(id, "sleep", `{"duration_ms":`+ms+`}`)
		c.Namespace = "clock"
		return modeltest.Calls(c)
	}
	m := modeltest.New(t, look("c1"), sleep("c2", "2400000"), look("c3"), sleep("c4", "19200000"), look("c5"),
		sleep("c6", "2400000"), look("c7"), modeltest.Answer("部署在 04:40 完成，没有报错，盯了 6 小时 40 分钟。"))
	var out bytes.Buffer
	if code := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, &out); code != 0 {
		t.Fatalf("exit code = %d\n%s", code, out.String())
	}
	for _, want := range []string{
		"03-02 22:00  you: 部署开始了", "03-02 22:00  the model looks: building the images\n",
		"03-02 22:00  the model sleeps for 40m0s\n", "03-02 22:40  the model looks: canary: 5% of the servers, watched until 04:00\n",
		"03-03 04:00  the model looks: rolling out: 60% of the servers\n", "03-03 04:40  the model looks: done: 100% of the servers, no errors\n",
		"03-03 04:40  the model: 部署在 04:40 完成", "\n6h40m0s of the night, 8 requests, ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	in := m.Prompts()[7].Input
	told := 0
	for _, it := range in {
		if it.Role == "developer" && len(it.Content) > 0 && strings.HasPrefix(it.Content[0].Text, "<current_time_reminder>") {
			told++
		}
	}
	if told != 4 { // at 22:00, and after each sleep
		t.Errorf("told the time %d times, want 4", told)
	}
}
