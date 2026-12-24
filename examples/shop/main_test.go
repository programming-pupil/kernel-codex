package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

func call(callID, namespace, name, arguments string) codexapi.Item {
	c := modeltest.Call(callID, name, arguments)
	c.Namespace = namespace
	return c
}

// TestRun runs the program on a fake model that looks for what it needs,
// finds it, and uses it.
func TestRun(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.ToolSearchCall("call_1", `{"query":"look up order details"}`)),
		modeltest.Calls(call("call_2", "orders", "get_order", `{"order_id":"O-88213"}`)),
		modeltest.Calls(modeltest.ToolSearchCall("call_3", `{"query":"refund an order","limit":3}`)),
		modeltest.Calls(call("call_4", "billing", "create_refund", `{"order_id":"O-88213","amount":35,"reason":"到货破损"}`)),
		modeltest.Answer("已退 35 元。"))
	var out bytes.Buffer
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, &out, "退 35 元"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{
		"in every request:   1 tools, ", "to look for:      120 tools, ",
		"  → 8 tools: orders.cancel_order, orders.add_order_note, orders.get_order, ", `"paid":128.00`,
		"  → 3 tools: reports.refund_rate, billing.create_refund, ", `"refund_id":"R-7001"`, "\n已退 35 元。\n\n5 requests: ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	for i, p := range m.Prompts() {
		if len(p.Tools) != 1 || p.Tools[0].Type != codexapi.ToolSearchTool {
			t.Errorf("request %d has %d tools, want tool_search alone", i+1, len(p.Tools))
		}
	}
}

// TestAll: with every tool in every request there is nothing to look for.
func TestAll(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(call("call_1", "orders", "get_order", `{"order_id":"O-1"}`)), modeltest.Answer("没有这个订单。"))
	var out bytes.Buffer
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna", ToolSearchFrom: -1}, &out, "O-1 呢？"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "in every request: 120 tools, ") || strings.Contains(out.String(), "to look for") ||
		!strings.Contains(out.String(), "→ error: no order O-1") {
		t.Errorf("printed\n%s", out.String())
	}
}
