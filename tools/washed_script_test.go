package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/wash"
)

// TestScriptIsWashed: what a script shows is washed, and the answer says of the
// colors that they are not there, and of the file that it has what was shown. If
// nothing came off, or nothing is to be washed, it says neither.
func TestScriptIsWashed(t *testing.T) {
	const colored = `for (let i = 0; i < 2000; i++) text("  1%\r100% \u001b[32mok\u001b[0m order " + i);`
	const plain = `for (let i = 0; i < 2000; i++) text("100% ok order " + i);`
	for _, tt := range []struct {
		name, source string
		wash         bool
		said         []string
		not          []string
	}{
		{"washed", colored, true, []string{"\n100% ok order 0\n100% ok order 1\n", wash.InColor + "\nAll of it as it was written (2,000 lines, "}, []string{"\x1b", "\r"}},
		{"not to be", colored, false, []string{"\n  1%\r100% \x1b[32mok\x1b[0m order 0\n", "All of it (2,000 lines, "}, []string{"[kcodex: "}},
		{"nothing to wash", plain, true, []string{"\n100% ok order 0\n", "All of it (2,000 lines, "}, []string{"[kcodex: "}},
	} {
		folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
		turn := Turn{Truncation: excerpt.InTokens(2000), Outputs: folder, Reader: spill.ByShell, Wash: tt.wash,
			Scriptable: []codexapi.Tool{CodeModeWait().Spec()},
			Nested: func(context.Context, codexapi.Item) (func() (codexapi.Result, bool), error) {
				panic("it calls no tool")
			}}
		r, err := codeMode{}.HandleParts(t.Context(), Call{Turn: turn, Freeform: true, Input: tt.source})
		if err != nil {
			t.Fatal(err)
		}
		got := r.String()
		for _, s := range tt.said {
			if !strings.Contains(got, s) {
				t.Errorf("%s: no %q in\n%.300s\n…\n%s", tt.name, s, got, got[max(0, len(got)-300):])
			}
		}
		for _, s := range tt.not {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q in\n%.300s\n…\n%s", tt.name, s, got, got[max(0, len(got)-300):])
			}
		}
		if !excerpt.Fits(got, excerpt.Gate(excerpt.InTokens(2000))) {
			t.Errorf("%s: %d tokens: the gate would cut it again", tt.name, excerpt.Tokens(got))
		}
		b, err := os.ReadFile(filepath.Join(folder.Dir(), "1.txt"))
		if want := map[bool]string{true: "  1%\r100% \x1b[32mok\x1b[0m order 0\n", false: "100% ok order 0\n"}[tt.source == colored]; err != nil || !strings.HasPrefix(string(b), want) {
			t.Errorf("%s: %v, the file begins with %.60q", tt.name, err, b)
		}
	}
}
