package kcodex_test

import (
	"context"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 47: tools in namespaces.

// searchIn is a search tool whose answers say which system it searched.
func searchIn(system string) kcodex.Tool {
	return kcodex.NewTool(kcodex.FunctionTool("search", "按关键词搜"+system+"。",
		[]byte(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)),
		func(_ context.Context, a struct{ Query string }) (string, error) {
			return system + "：" + a.Query, nil
		})
}

// TestNamespacedCall: two systems each with a search tool, each in its
// namespace. The model calls tickets' search, as the real server did; that
// one runs, and the call goes back into the history as it came, namespace
// and all, for the server to see which search it called.
func TestNamespacedCall(t *testing.T) {
	var ts []kcodex.Tool
	ts = append(ts, kcodex.Namespaced("crm", "客户管理系统。", searchIn("客户"))...)
	ts = append(ts, kcodex.Namespaced("tickets", "工单系统。", searchIn("工单"))...)
	call := codexapi.Item{Type: "function_call", CallID: "call_1", Namespace: "tickets", Name: "search", Arguments: `{"query":"登录失败"}`}
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Tools: ts}},
				modeltest.Calls(call), modeltest.Answer("找到了。"))
			if _, err := h.Run("查登录失败的工单"); err != nil {
				t.Fatal(err)
			}
			ps := h.Prompts()
			var names []string
			for _, tool := range ps[0].Tools {
				names = append(names, tool.Type+" "+strings.Join(tool.QualifiedNames(), ","))
			}
			if got := strings.Join(names, " | "); got != "namespace crm.search | namespace tickets.search" {
				t.Errorf("the tools sent: %s", got)
			}
			var back *codexapi.Item
			for i, it := range ps[1].Input {
				switch it.Type {
				case "function_call":
					back = &ps[1].Input[i]
				case "function_call_output":
					if it.Output != "工单：登录失败" {
						t.Errorf("the call ran as %q, want tickets' search", it.Output)
					}
				}
			}
			if back == nil || back.Namespace != "tickets" || back.Name != "search" {
				t.Errorf("the call went back as %+v, want it in namespace tickets", back)
			}
		})
	}
}
