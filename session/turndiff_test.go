//go:build unix

package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 57: what a turn changed.

// patchConfig is config(m) with apply_patch and exec_command, run in a
// temp dir with the file a.txt in it, which it returns too.
func patchConfig(t *testing.T, m *modeltest.Model) (Config, string) {
	cfg, dir := execConfig(t, m)
	r := tools.MustRegistry(tools.ExecCommand(), tools.WriteStdin(), tools.ApplyPatch())
	cfg.Engine.Tools = r.Specs()
	cfg.Engine.RunCall = r.RunCall
	writeFile(t, dir, "1\n2\n3\n")
	return cfg, dir
}

func writeFile(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

// change is a call that changes a line of a.txt.
func change(id, from, to string) codexapi.Item {
	return modeltest.Call(id, "apply_patch",
		fmt.Sprintf(`{"input":"*** Begin Patch\n*** Update File: a.txt\n@@\n-%s\n+%s\n*** End Patch"}`, from, to))
}

// diffs reads the events of turn id to its last, and returns what the
// TurnDiffs said, and the last event.
func diffs(t *testing.T, s *Session, id string) (got []string, last Event) {
	t.Helper()
	for {
		ev := next(t, s)
		switch m := ev.Msg.(type) {
		case TurnComplete, TurnAborted:
			if ev.ID == id {
				return got, ev
			}
		case TurnEvent:
			if d, ok := m.Event.(engine.TurnDiff); ok && ev.ID == id {
				got = append(got, strings.Join(append([]string{fmt.Sprint(d.Files)}, d.Notes()...), "; "))
			}
		}
	}
}

// Each turn has a diff of its own, which says at each change all the turn
// did so far. What a command does to a file a patch changed is seen as the
// turn ends.
func TestTurnDiff(t *testing.T) {
	cfg, dir := patchConfig(t, modeltest.New(t,
		modeltest.Calls(change("c1", "1", "one")),
		modeltest.Calls(change("c2", "2", "two")),
		modeltest.Answer("改了两行。"),
		modeltest.Calls(change("c3", "3", "three")),
		modeltest.Calls(modeltest.Call("c4", "exec_command", `{"cmd":"echo 4 >> a.txt"}`)),
		modeltest.Answer("又改了一行。"),
		modeltest.Answer("没改。")))
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	for _, tt := range []struct {
		id   string
		want []string
	}{
		{"1", []string{"[M a.txt +1 -1]", "[M a.txt +2 -2]"}},
		{"2", []string{"[M a.txt +1 -1]", "[M a.txt +2 -1]; " +
			"Something other than a patch changed a.txt: a command, or you. The diff has that too.; " +
			"A command ran too. If it changed other files, the diff does not have them."}},
		{"3", nil},
	} {
		if _, err := s.StartTurn(t.Context(), "改"); err != nil {
			t.Fatal(err)
		}
		if got, _ := diffs(t, s, tt.id); !slices.Equal(got, tt.want) {
			t.Errorf("turn %s:\n got %q\nwant %q", tt.id, got, tt.want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(data) != "one\ntwo\nthree\n4\n" {
		t.Errorf("a.txt is %q", data)
	}
}

// A turn stopped has changed what it has: its last diff comes before
// TurnAborted, as the files are then. Codex sends that one only for a turn
// that ends by itself.
func TestTurnDiffInterrupted(t *testing.T) {
	g := modeltest.NewGate()
	cfg, dir := patchConfig(t, modeltest.New(t,
		modeltest.Calls(change("c1", "1", "one")),
		modeltest.Answer("改好了。").Hold(0, g)))
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	if _, err := s.StartTurn(t.Context(), "改"); err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	writeFile(t, dir, "one\n2\n")
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	got, last := diffs(t, s, "1")
	if len(got) != 2 || !strings.HasPrefix(got[1], "[M a.txt +1 -2]; Something other") {
		t.Errorf("diffs %q, want the second as the file is now", got)
	}
	if _, ok := last.Msg.(TurnAborted); !ok {
		t.Errorf("the last event is %s", describe(last))
	}
}

// patchTask runs a patch each time it runs, and as it first does, waits
// until something is steered in.
type patchTask struct{ st steerTask }

func (patchTask) kind() taskKind { return kindRegular }

func (p patchTask) run(ctx context.Context, tc *turnContext, input string) (engine.Result, error) {
	n := map[bool]string{true: "1", false: "2"}[input != ""]
	if _, err := tc.diff.Patch(ctx, tc.cfg.Cwd, "*** Begin Patch\n*** Update File: a.txt\n@@\n-"+n+"\n+x\n*** End Patch"); err != nil {
		return engine.Result{}, err
	}
	return p.st.run(ctx, tc, input)
}

// Input steered in at the last moment has the turn go on: it is one turn,
// with one diff.
func TestTurnDiffGoesOn(t *testing.T) {
	cfg, _ := patchConfig(t, modeltest.New(t))
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	st := newSteerTask()
	if _, err := s.start(t.Context(), patchTask{st}, "改第一行"); err != nil {
		t.Fatal(err)
	}
	within(t, "the first run", func() struct{} { return <-st.started })
	if r, err := s.StartOrSteer(t.Context(), "第二行也改"); err != nil || !r.Steered {
		t.Fatalf("StartOrSteer = %+v, %v; want steered in", r, err)
	}
	close(st.letGo)
	if got, want := first(diffs(t, s, "1")), []string{"[M a.txt +1 -1]", "[M a.txt +2 -2]"}; !slices.Equal(got, want) {
		t.Errorf("diffs %q, want %q", got, want)
	}
}

func first(got []string, _ Event) []string { return got }

// The diff is not written down: the calls that made it are.
func TestTurnDiffNotWritten(t *testing.T) {
	cfg, _ := patchConfig(t, modeltest.New(t,
		modeltest.Calls(change("c1", "1", "one")), modeltest.Answer("改好了。")))
	dir := t.TempDir()
	cfg.Rollout = newRollout(t, dir, nil)
	s := Start(t.Context(), cfg)
	if _, err := s.StartTurn(t.Context(), "改"); err != nil {
		t.Fatal(err)
	}
	if got := first(diffs(t, s, "1")); len(got) != 1 {
		t.Errorf("diffs %q, want one", got)
	}
	shutdown(s)
	files, _ := filepath.Glob(filepath.Join(dir, "*/*/*/*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("files %q", files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "diff --git") || !strings.Contains(string(data), "apply_patch") {
		t.Errorf("the file has the diff, or not the call:\n%s", data)
	}
}
