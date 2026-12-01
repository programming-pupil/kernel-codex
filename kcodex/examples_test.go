package kcodex

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/programming-pupil/kernel-codex"

// TestExamplesUseKcodexOnly: an example is a program like any other, so
// of this module it imports package kcodex, and nothing below it. If one
// needs more, kcodex should export it. Their tests may use the fake model.
// Codex keeps its sample to codex-core-api the same way, with a comment in
// its Cargo.toml (thread-manager-sample).
func TestExamplesUseKcodexOnly(t *testing.T) {
	files, err := filepath.Glob("../examples/*/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(path, module+"/") && path != module+"/kcodex" {
				t.Errorf("%s imports %s; an example uses package kcodex alone", name, path)
			}
		}
	}
}
