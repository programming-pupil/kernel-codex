package fragment_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestNotedNowhereElse: a message in the conversation is made in one of a few
// places, which note whose it is as they make it; and whose it is, is asked of
// the notes. What goes around either is named here, with the reason, or fails.
// Lesson 87.
func TestNotedNowhereElse(t *testing.T) {
	makes := map[string]string{ // who may make a message without a note, or make up notes
		"fragment/fragment.go":   "New: all that kcodex says",
		"fragment/context.go":    "HostContext: what a program brings",
		"userinput/userinput.go": "Message: what the user says",
		"userinput/kept.go":      "what is kept of it in a shorter conversation (Lesson 95)",
		"session/images.go":      "a picture of the user's that is left out, or made smaller",
		"session/pictures.go":    "the same, for a model that sees none",
		"engine/turn.go":         "RunTurn's own user message, for a program with no session; and none for a Model's words",
		"history/history.go":     "copies them",
		"session/search.go":      "the last words of the conversation, for the search: they are not kept",
		"trial/file.go":          "a trial's first words: there is no session",
		"declared/declared.go":   "the tools, which are no message",
		"cmd/kcodex/turn.go":     "from before there were sessions", "cmd/kcodex/events.go": "the same", "cmd/kcodex/pipeline.go": "the same",
		"cmd/kcodex/debug.go": "the same", "cmd/kcodex/chat.go": "the same", "cmd/kcodex/call.go": "the same",
	}
	found := map[string]bool{}
	files := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.ToSlash(path), "../")
		if d.IsDir() {
			if slices.Contains([]string{"codexapi", "examples", ".git", "model/modeltest"}, name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		files++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		made := func(n ast.Node, what string) {
			found[name] = true
			if makes[name] == "" {
				t.Errorf("%s: %s: say it with fragment.New, or userinput.Input's Message", fset.Position(n.Pos()), what)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				switch pkg, _ := n.X.(*ast.Ident); {
				case n.Sel.Name == "UserMessage" || n.Sel.Name == "DeveloperMessage":
					made(n, "a message that nobody notes")
				case pkg != nil && pkg.Name == "userinput" && (n.Sel.Name == "Said" || n.Sel.Name == "ByKcodex"):
					t.Errorf("%s goes by the marks: SaidIn and ByUser go by the notes", fset.Position(n.Pos()))
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Item" {
					for _, e := range n.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							if key, _ := kv.Key.(*ast.Ident); key != nil && (key.Name == "Role" || key.Name == "Notes") {
								made(n, "an item with a role, or notes, of its own")
							}
						}
					}
				}
			case *ast.AssignStmt:
				for _, l := range n.Lhs {
					if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "Notes" {
						made(n, "notes made up")
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range makes {
		if !found[name] {
			t.Errorf("%s makes no message any more: take it off the list", name)
		}
	}
	if files < 100 {
		t.Errorf("looked at %d files: is this the repository?", files)
	}
}
