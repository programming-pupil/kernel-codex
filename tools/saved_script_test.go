package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
)

// holdSpec is a tool that returns when a test says so: what a script shows
// after it, the answer the test waited for does not have.
var holdSpec = codexapi.Tool{Type: "function", Name: "hold", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}

// TestScriptsAreSaved: what a script shows goes to one file, however often the
// model looks. The answers that are cut name it; if none is, there is none.
func TestScriptsAreSaved(t *testing.T) {
	const line = "2031-05-06 07:00:00 INFO order=48213 status=ok"
	big := func(n string) string { return "for (let i = 0; i < " + n + "; i++) text('" + line + " ' + i);\n" }
	for _, tt := range []struct {
		name    string
		calls   []string // exec, then what wait is asked
		says    []string // how each answer ends, PATH for the file
		saved   string   // in the file, by its start and its end
		noFiles bool
	}{
		{"it shows little", []string{"text('ok')"}, []string{"\nok"}, "", true},
		{"it shows a lot", []string{big("3000")}, []string{"\nAll of it (3,000 lines, 154,889 bytes) is in PATH: HOW."}, "0\n…2999", false},
		{"it shows a lot, twice", []string{"text('first');" + big("3000") + "yield_control(); await tools.hold({}); " + big("3000"), `{"cell_id":"1"}`}, []string{
			"\nAll of it so far (3,001 lines, 154,895 bytes) is in PATH, and what comes goes there: HOW.",
			"\nAll of it (6,001 lines, 309,785 bytes) is in PATH: HOW."}, "first\n" + line + " 0\n…2999", false},
		{"more than is kept for it", []string{big("30000")}, []string{"\nAll of it (30,000 lines, 1,578,889 bytes) is in PATH: HOW."}, "0\n…29999", false},
		{"it fails", []string{big("3000") + "throw new Error('no more')"},
			[]string{"\nScript error:\nError: no more\n    at line 2, column 7\nAll of it (3,000 lines, 154,889 bytes) is in PATH: HOW."}, "0\n…2999", false},
		{"it reads what is saved", []string{"const file = 'DIR/1.txt'; " + big("3000")}, []string{"\n" + spill.NotAgain}, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
			path := filepath.Join(folder.Dir(), "1.txt")
			cells := NewCells(0)
			answered := make(chan struct{}) // the first call, and what is shown from then on is for the second
			turn := Turn{Truncation: excerpt.InTokens(2000), Outputs: folder, Reader: spill.ByShell, Cells: cells, Outlive: engine.Outlive,
				Scriptable: []codexapi.Tool{CodeModeWait().Spec(), holdSpec},
				Nested: func(context.Context, codexapi.Item) (func() (codexapi.Result, bool), error) {
					return func() (codexapi.Result, bool) { <-answered; return codexapi.Result{Text: "go on"}, true }, nil
				}}
			for i, input := range tt.calls {
				call, run := Call{Turn: turn, Freeform: true, Input: strings.ReplaceAll(input, "DIR", folder.Dir())}, codeMode{}.HandleParts
				if i > 0 {
					call, run = Call{Turn: turn, Arguments: input}, codeModeWait{}.HandleParts
				}
				r, err := run(t.Context(), call)
				if failure := (*Failure)(nil); errors.As(err, &failure) {
					r, err = failure.Result, nil
				}
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					close(answered)
				}
				want := strings.NewReplacer("PATH", path, "HOW", string(spill.ByShell)).Replace(tt.says[i])
				if got := r.String(); !strings.HasSuffix(got, want) || !excerpt.Fits(got, excerpt.Gate(turn.Truncation)) {
					t.Errorf("%d. %d tokens, want it to end in %q: %.300s\n…\n%s", i, excerpt.Tokens(got), want, got, got[max(0, len(got)-500):])
				}
				if strings.Contains(r.String(), "too many to keep") {
					t.Errorf("%d. all of it is there, and it says some is gone", i)
				}
				if said := strings.Contains(want, path); said != (r.Cut.File == path) {
					t.Errorf("%d. the client is told %+v", i, r.Cut)
				}
			}
			cells.Close()
			es, _ := os.ReadDir(folder.Dir())
			if tt.noFiles {
				if len(es) != 0 {
					t.Errorf("%v on disk", es)
				}
				return
			}
			b, err := os.ReadFile(path)
			start, end, _ := strings.Cut(tt.saved, "…")
			if !strings.HasPrefix(start, "first") {
				start = line + " " + start
			}
			if err != nil || len(es) != 1 || !strings.HasPrefix(string(b), start) || !strings.HasSuffix(string(b), " "+end) {
				t.Errorf("%v, %d files, %d bytes: %.60q … %q", err, len(es), len(b), b, b[max(0, len(b)-60):])
			}
		})
	}
}

// TestScriptNobodyLooksAt: what a script showed after the last look is on disk as
// long as it runs, for the model may look again, and gone once it cannot.
func TestScriptNobodyLooksAt(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	files := func() string { return filesIn(folder) }
	// The script calls hold twice: before it shows a lot, so that the first
	// answer, which takes what is there by then, has none of it; and after.
	answered, shown := make(chan struct{}), make(chan struct{})
	held := 0
	cells := NewCells(0)
	t.Cleanup(cells.Close)
	turn := Turn{Truncation: excerpt.InTokens(2000), Outputs: folder, Reader: spill.ByShell, Cells: cells, Outlive: engine.Outlive,
		Scriptable: []codexapi.Tool{CodeModeWait().Spec(), holdSpec},
		Nested: func(ctx context.Context, _ codexapi.Item) (func() (codexapi.Result, bool), error) {
			if held++; held == 1 {
				return func() (codexapi.Result, bool) { <-answered; return codexapi.Result{Text: "go on"}, true }, nil
			}
			close(shown)
			return func() (codexapi.Result, bool) { <-ctx.Done(); return codexapi.Result{}, false }, nil
		}}
	r, err := codeMode{}.HandleParts(t.Context(), Call{Turn: turn, Freeform: true,
		Input: "yield_control(); await tools.hold({}); for (let i = 0; i < 3000; i++) text('2031-05-06 07:00:00 INFO order=48213 status=ok ' + i); await tools.hold({})"})
	if err != nil || strings.Contains(r.String(), folder.Dir()) || files() != "" {
		t.Fatalf("%v, %q on disk before it showed anything: %s", err, files(), r.String())
	}
	close(answered)
	select {
	case <-shown:
	case <-time.After(20 * time.Second):
		t.Fatal("it does not show it")
	}
	if files() != "1.part" {
		t.Errorf("%q on disk while it runs", files())
	}
	cells.Close()
	if files() != "" {
		t.Errorf("%q on disk, and nobody was told of it", files())
	}
}

// TestScriptsLetGo: of the scripts that are over and nobody asks about, a few are
// kept to be asked about; what the others showed goes with them.
func TestScriptsLetGo(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	cells := NewCells(0)
	t.Cleanup(cells.Close)
	for i := range maxKept + 2 {
		answered := make(chan struct{})
		turn := Turn{Truncation: excerpt.InTokens(2000), Outputs: folder, Reader: spill.ByShell, Cells: cells, Outlive: engine.Outlive,
			Scriptable: []codexapi.Tool{CodeModeWait().Spec(), holdSpec},
			Nested: func(context.Context, codexapi.Item) (func() (codexapi.Result, bool), error) {
				return func() (codexapi.Result, bool) { <-answered; return codexapi.Result{Text: "go on"}, true }, nil
			}}
		if _, err := (codeMode{}).HandleParts(t.Context(), Call{Turn: turn, Freeform: true,
			Input: "yield_control(); await tools.hold({}); for (let i = 0; i < 1500; i++) text('2031-05-06 07:00:00 INFO order=48213 status=ok ' + i);"}); err != nil {
			t.Fatal(err)
		}
		if i == maxKept+1 { // the one before was one too many, and this one's start lets go of the first
			if got := filesIn(folder); got != "2.part 3.part 4.part 5.part 6.part 7.part 8.part 9.part" {
				t.Errorf("on disk: %s", got)
			}
		}
		close(answered)
		<-cells.cells[len(cells.cells)-1].Over()
	}
}

// filesIn are the names of the files in f's folder.
func filesIn(f *spill.Folder) string {
	es, _ := os.ReadDir(f.Dir())
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// TestScriptOutputFits: the model that keeps a lot gets all of it, and no file is
// left: whether the script may run on, or the call waits for its end.
func TestScriptOutputFits(t *testing.T) {
	cells := NewCells(0)
	t.Cleanup(cells.Close)
	for _, tt := range []struct {
		name  string
		cells *Cells
		most  int64
		files int
	}{{"it may run on", cells, 100_000, 0}, {"the call waits", nil, 100_000, 0}, {"the call waits, and it is too much", nil, 2000, 1}} {
		folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
		turn := Turn{Truncation: excerpt.InTokens(tt.most), Outputs: folder, Reader: spill.ByShell, Cells: tt.cells, Outlive: engine.Outlive,
			Scriptable: []codexapi.Tool{CodeModeWait().Spec()},
			Nested: func(context.Context, codexapi.Item) (func() (codexapi.Result, bool), error) {
				panic("it calls no tool")
			}}
		r, err := codeMode{}.HandleParts(t.Context(), Call{Turn: turn, Freeform: true, Input: "for (let i = 0; i < 3000; i++) text('2031-05-06 07:00:00 INFO order=48213 status=ok ' + i);"})
		if err != nil {
			t.Fatal(err)
		}
		es, _ := os.ReadDir(folder.Dir())
		if said := strings.Contains(r.String(), " is in "+folder.Dir()); len(es) != tt.files || said != (tt.files == 1) || !strings.Contains(r.String(), " 2999") {
			t.Errorf("%s: %v on disk, %v: %s", tt.name, es, said, r.String()[max(0, len(r.String())-300):])
		}
	}
}
