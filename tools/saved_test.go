//go:build unix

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
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// run runs cmd as the model would in turn.
func (turn Turn) run(ctx context.Context, t *testing.T, cmd string) codexapi.Result {
	t.Helper()
	b := strings.ReplaceAll(cmd, `"`, `\"`)
	r, err := execCommand{}.HandleParts(ctx, Call{ID: "c", Turn: turn, Arguments: `{"yield_time_ms":30000,"cmd":"` + b + `"}`})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The answer of a command names the file, a command that reads it makes no
// other, and one a script runs is saved only if the script does not get all.
func TestCommandsAreSaved(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	m := unifiedexec.NewManager()
	t.Cleanup(m.Close)
	turn := Turn{Terminals: m, Cwd: t.TempDir(), Truncation: excerpt.InTokens(2000), Outputs: folder, Reader: spill.ByShell}
	left := func(want ...string) {
		t.Helper()
		es, err := os.ReadDir(folder.Dir())
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		var got []string
		for _, e := range es {
			got = append(got, e.Name())
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%v on disk, want %v", got, want)
		}
	}
	const big = "seq 1 20000"
	path := filepath.Join(folder.Dir(), "2.txt") // 1 was that of the script's: no two outputs have one name

	inScript := context.WithValue(t.Context(), scriptKey{}, true)
	if r := turn.run(inScript, t, big); strings.Contains(r.Text, path) || strings.Contains(r.Data.(unifiedexec.Data).Output, path) || r.Cut.File != "" {
		t.Errorf("for a script: %+v", r.Cut)
	}
	left()

	r := turn.run(t.Context(), t, big)
	if !strings.HasSuffix(r.Text, "\nAll of it (20,000 lines, 108,894 bytes) is in "+path+": "+string(spill.ByShell)+".") || r.Cut.File != path || r.Cut.NotSaved != "" {
		t.Errorf("%+v, %s", r.Cut, r.Text[len(r.Text)-300:])
	}
	left("2.txt")

	for _, cmd := range []string{"cat " + path, "cat '" + path + "' | tr 1 2", "cd " + folder.Dir() + " && cat 2.txt"} {
		if r := turn.run(t.Context(), t, cmd); !strings.HasSuffix(r.Text, "\n"+spill.NotAgain) || r.Cut.File != "" {
			t.Errorf("%s: %+v, %s", cmd, r.Cut, r.Text[max(0, len(r.Text)-300):])
		}
	}
	if r := turn.run(t.Context(), t, "sed -n 15000,15002p "+path); !strings.HasSuffix(r.Text, "Output:\n15000\n15001\n15002\n") {
		t.Errorf("a part of it: %s", r.Text)
	}
	left("2.txt")

	// However little the model keeps, the path is in it, and the gate lets it by.
	for n := int64(100); n < 1500; n += n / 5 {
		turn.Truncation = excerpt.InTokens(n)
		if !folder.Worth(turn.Truncation, turn.Reader) {
			continue
		}
		if r := turn.run(t.Context(), t, big); !strings.HasSuffix(r.Text, ".txt: "+string(spill.ByShell)+".") || !excerpt.Fits(r.Text, excerpt.Gate(turn.Truncation)) {
			t.Errorf("of %d tokens, it gets %d: %s", n, excerpt.Tokens(r.Text), r.Text)
		}
	}
	// A model that keeps all of it is told of nothing, and there is nothing.
	before, _ := os.ReadDir(folder.Dir())
	turn.Truncation = excerpt.InTokens(100_000)
	if r := turn.run(t.Context(), t, big); strings.Contains(r.Text, folder.Dir()) || !strings.Contains(r.Text, "\n10000\n") {
		t.Errorf("%s", r.Text[len(r.Text)-300:])
	}
	if after, _ := os.ReadDir(folder.Dir()); len(after) != len(before) {
		t.Errorf("%v on disk", after)
	}
	turn.Truncation = excerpt.InTokens(2000)

	turn.Outputs, turn.Reader = nil, "" // nothing is saved: as before
	if r := turn.run(t.Context(), t, big); !strings.HasSuffix(r.Text, "\n19999\n20000\n") || r.Cut.Of == 0 || r.Cut.File != "" || r.Cut.NotSaved != "" {
		t.Errorf("%+v, %s", r.Cut, r.Text[len(r.Text)-300:])
	}
}

func TestOutputReader(t *testing.T) {
	own := codexapi.FunctionTool("exec_command", "runs an SQL command", []byte(`{}`))
	for _, tt := range []struct {
		name  string
		ts    []codexapi.Tool
		shell bool
		want  spill.Reader
	}{
		{"a shell", []codexapi.Tool{execCommandSpec}, true, spill.ByShell},
		{"both", []codexapi.Tool{readFileSpec, execCommandSpec}, true, spill.ByShell},
		{"a model that gets no shell", []codexapi.Tool{readFileSpec, execCommandSpec}, false, spill.ByReadFile},
		{"neither", []codexapi.Tool{execCommandSpec}, false, ""},
		{"a tool of the program's that has the name", []codexapi.Tool{own}, true, ""},
		{"none", nil, true, ""},
	} {
		if got := OutputReader(tt.ts, tt.shell); got != tt.want {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
}
