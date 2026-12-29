package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDebugToolSearch searches the tools of examples/shop. Lesson 65.
func TestDebugToolSearch(t *testing.T) {
	const shop = "../../examples/shop/catalog.json"
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"what the model is told", nil, []string{
			"bytes in every request, for the 37,898 bytes of 120 tools\n\nFinds tools that are not in your list. ",
			"\n\nin the conversation, and again when it is another: ", " bytes\n\n<tools>\nMore tools, for tool_search to find, ",
			"\n- billing: Invoices, payments and refunds for customer orders.\n"}},
		{"by what it does", []string{"give a customer their money back"}, []string{
			"\"give a customer their money back\": 8 of 120 tools, ", "  billing.create_refund\n"}},
		{"by name, and by nothing it has", []string{"billing.create_refund", "退款"}, []string{
			"\n  1  by name  billing.create_refund\n  2  ", "\n\n\"退款\": 0 of 120 tools, "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			if code := runDebug(append([]string{"tool-search", shop}, tc.args...), &out, &errs); code != 0 {
				t.Fatalf("exit status %d: %s", code, errs.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("no %q in\n%s", want, out.String())
				}
			}
		})
	}
	var out, errs bytes.Buffer
	if code := runDebug([]string{"tool-search", "-v", "-n", "2", shop, "Which parcels are late?"}, &out, &errs); code != 0 ||
		!strings.Contains(out.String(), "2 of 120 tools") || !strings.Contains(out.String(), "\n  looked for: parcel lat\n") {
		t.Errorf("-v -n 2: exit status %d, %s%s", code, out.String(), errs.String())
	}
}

// TestDebugToolSearchFile: the file may hold the tools under "tools"; one
// that is not of tools, or of a tool no session would take, is refused.
func TestDebugToolSearchFile(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		code       int
		want       string
	}{
		{"an object", `{"tools":[{"type":"function","name":"ping","description":"Answer.","parameters":{"type":"object","properties":{}}}]}`, 0, "1 of 1 tool,"},
		{"not JSON", `ping`, 1, "want a JSON array of tools"},
		{"no tools", `{"tool":[]}`, 1, "want a JSON array of tools"},
		{"a tool without a name", `[{"type":"function","parameters":{}}]`, 1, "tools.json: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tools.json")
			if err := os.WriteFile(path, []byte(tc.file), 0o644); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if code := runDebug([]string{"tool-search", path, "ping"}, &out, &out); code != tc.code || !strings.Contains(out.String(), tc.want) {
				t.Errorf("exit status %d, printed %q; want %d, %q", code, out.String(), tc.code, tc.want)
			}
		})
	}
	var out bytes.Buffer
	for _, args := range [][]string{{"tool-search"}, {"tool-search", "-n", "0", "x"}, {"tool-search", "-n", "21", "x"}} {
		if code := runDebug(args, &out, &out); code != 2 {
			t.Errorf("%q: exit status %d, want 2", args, code)
		}
	}
}
