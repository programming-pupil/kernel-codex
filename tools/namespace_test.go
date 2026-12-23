package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

var queryArgs = json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)

// search returns a search tool whose answers say which system it searched.
func search(system string) tools.Tool {
	return tools.New(codexapi.FunctionTool("search", "按关键词搜"+system+"。", queryArgs),
		func(_ context.Context, a struct{ Query string }) (string, error) {
			return system + "：" + a.Query, nil
		})
}

// TestTwoSearches: two sources each with a search tool. Without
// namespaces the registry refuses the second; in namespaces both are
// there, and a call goes to the one its namespace says.
func TestTwoSearches(t *testing.T) {
	if _, err := tools.NewRegistry(search("客户"), search("工单")); err == nil || err.Error() != "tools: tool search registered twice" {
		t.Fatalf("NewRegistry = %v", err)
	}
	var ts []tools.Tool
	ts = append(ts, tools.Namespaced("crm", "客户管理系统。", search("客户"))...)
	ts = append(ts, tools.Namespaced("tickets", "工单系统。", search("工单"))...)
	r := tools.MustRegistry(ts...)
	for _, tc := range []struct{ namespace, name, want string }{
		{"tickets", "search", "工单：登录失败"},
		{"crm", "search", "客户：登录失败"},
		{"", "search", "error: unknown tool search"},
		{"crm", "lookup", "error: unknown tool crm.lookup"},
	} {
		call := codexapi.Item{Type: "function_call", CallID: "c1", Namespace: tc.namespace, Name: tc.name, Arguments: `{"query":"登录失败"}`}
		if got := r.Run(context.Background(), call); got != tc.want {
			t.Errorf("Run(%s) = %q, want %q", call.QualifiedName(), got, tc.want)
		}
	}
	if _, err := tools.NewRegistry(append(ts, tools.Namespaced("crm", "", search("客户"))...)...); err == nil ||
		err.Error() != "tools: tool crm.search registered twice" {
		t.Errorf("NewRegistry with crm's search twice = %v", err)
	}
}

// TestNamespacesMerge: what the model sees. Tools put in one namespace at
// different places become one namespace, where the first was, in the order
// registered; its description is the first that is not "". Plain tools
// stay where they were.
func TestNamespacesMerge(t *testing.T) {
	var ts []tools.Tool
	ts = append(ts, named("a"))
	ts = append(ts, tools.Namespaced("crm", "", named("find"))...)
	ts = append(ts, named("b"))
	ts = append(ts, tools.Namespaced("crm", "客户管理系统。", named("orders"), named("notes"))...)
	specs := tools.MustRegistry(ts...).Specs()
	b, _ := json.Marshal(specs)
	var got []string
	for _, s := range specs {
		got = append(got, strings.Join(s.QualifiedNames(), "+"))
	}
	if want := "a | crm.find+crm.orders+crm.notes | b"; strings.Join(got, " | ") != want {
		t.Errorf("Specs = %s, want %s\n%s", strings.Join(got, " | "), want, b)
	}
	if specs[1].Description != "客户管理系统。" {
		t.Errorf("crm's description is %q", specs[1].Description)
	}
	// Specs is a copy: changing it changes nothing the next request sends.
	specs[1].Tools[0].Name = "changed"
	if again := tools.MustRegistry(ts...).Specs(); again[1].Tools[0].Name != "find" {
		t.Error("Specs shares the namespace's tools")
	}
}

// TestNamespacedChecks: the namespace's name is held to the same rule as a
// tool's; "functions" (or "") is no namespace; a tool that may run
// alongside others still may.
func TestNamespacedChecks(t *testing.T) {
	if _, err := tools.NewRegistry(tools.Namespaced("crm.v2", "", named("find"))...); err == nil ||
		!strings.Contains(err.Error(), `tool name "crm.v2"`) {
		t.Errorf("NewRegistry with namespace crm.v2 = %v", err)
	}
	plain := tools.Namespaced("functions", "", named("find"))
	if spec := plain[0].Spec(); spec.Type != "function" {
		t.Errorf(`Namespaced("functions") made a %s`, spec.Type)
	}
	r := tools.MustRegistry(tools.Namespaced("files", "", tools.ReadFile(nil), named("touch"))...)
	for name, want := range map[string]bool{"files.read_file": true, "files.touch": false, "read_file": false} {
		if got := r.Parallel(name); got != want {
			t.Errorf("Parallel(%q) = %v, want %v", name, got, want)
		}
	}
	// A call to a function of "functions" is the plain function.
	r = tools.MustRegistry(named("find"))
	if got := r.Run(context.Background(), codexapi.Item{Namespace: "functions", Name: "find", Arguments: `{}`}); got != "find" {
		t.Errorf("Run(functions.find) = %q", got)
	}
}
