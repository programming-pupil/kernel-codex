package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

const table = `
[filesystem]
":root" = "read"
[filesystem.":workspace_roots"]
"." = "write"
"docs" = "read"
"config/secrets.yaml" = "deny"
`

// TestBackroom: the file that is denied is in no answer; the one that is there to be read is changed once
// somebody has said so, and not before.
func TestBackroom(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "shop")
	for name, text := range map[string]string{"shop/config/secrets.yaml": "token: fake\n", "shop/config/app.yaml": "port: 1\n", "shop/docs/price.md": "tea 3\n", "shop.toml": table, "bad.toml": "[filesystem]\n\"config\" = \"deny\"\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(top, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	patch := `{"input":"*** Begin Patch\n*** Update File: docs/price.md\n@@\n-tea 3\n+tea 4\n*** End Patch"}`
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"config/secrets.yaml"}`), modeltest.Call("c2", "read_file", `{"path":"config/app.yaml"}`)),
		modeltest.Calls(modeltest.Call("c3", "apply_patch", patch)), modeltest.Answer("没改成。"), modeltest.Calls(modeltest.Call("c4", "apply_patch", patch)), modeltest.Answer("改好了。"))
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna"}
	if err := permit(&cfg, filepath.Join(top, "shop.toml")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), cfg, dir, strings.NewReader("n\ny\n"), &out, []string{"看看 config，茶改成 4 块", "这回可以"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"/shop/config/secrets.yaml is not to be read", "  ← port: 1\n",
		"/shop/docs/price.md is not to be written: the permissions have \":workspace_roots/docs = read\"\n    y or n: ", "  × apply_patch ", "it: 改好了。\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "fake") || strings.Count(got, "y or n: ") != 2 {
		t.Errorf("it says\n%s", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "docs", "price.md")); err != nil || string(b) != "tea 4\n" {
		t.Errorf("price.md: %q, %v", b, err)
	}
	if err := permit(&cfg, filepath.Join(top, "bad.toml")); err == nil {
		t.Error("a table with a mistake in it is taken")
	}
}
