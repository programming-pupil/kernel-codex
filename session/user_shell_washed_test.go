package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/wash"
)

// TestUserShellWashed: what the user's own command wrote, the user gets as it
// came, and the model washed, if it is to be; a file, if there is one, has it as
// it came.
func TestUserShellWashed(t *testing.T) {
	const command = `i=0; while [ $i -lt 90 ]; do printf '\r\033[33m%d of 90\033[0m' $i; i=$((i+1)); done; printf '\r\033[Kdone\n'; i=0; while [ $i -lt 1700 ]; do echo refused; i=$((i+1)); done`
	for _, washed := range []bool{true, false} {
		c := saves(modeltest.New(t), filepath.Join(t.TempDir(), spill.SubDir))
		c.WashOutputs = washed
		c.Lookup = func(string) models.Info {
			return models.Info{TruncationPolicy: models.TruncationPolicy{Mode: models.Tokens, Limit: 1000}}
		}
		s := Start(t.Context(), c)
		next(t, s) // SessionConfigured
		shell(t, s, command)
		var done ShellDone
		for {
			ev := next(t, s)
			if d, ok := ev.Msg.(ShellDone); ok {
				done = d
			}
			if _, ok := ev.Msg.(TurnComplete); ok {
				break
			}
		}
		if n := strings.Count(done.Output, "\r\x1b[33m"); n != 90 || strings.Count(done.Output, "refused\n") != 1700 {
			t.Errorf("washed %v: the user sees the progress %d times: %q", washed, n, done.Output[:200])
		}
		got := lastRecord(s)
		_, got, _ = strings.Cut(got, "\nOutput:\n")
		want := "done\nrefused\n" + wash.Note(1, 1700) + "\n" + wash.InColor + "\n</result>\n</user_shell_command>"
		files, _ := filepath.Glob(filepath.Join(c.OutputsDir, "*", "*.txt"))
		if washed && (got != want || len(files) != 0) {
			t.Errorf("the model reads %q\nwant %q; %v", got, want, files)
		}
		if !washed {
			if len(files) != 1 || !strings.Contains(got, "\r\x1b[33m1 of 90") || !strings.Contains(got, " tokens truncated…") {
				t.Fatalf("not washed, the model reads %q; %v", got, files)
			}
			if b, err := os.ReadFile(files[0]); err != nil || string(b) != done.Output {
				t.Errorf("%v, %d bytes in the file", err, len(b))
			}
		}
		shutdown(s)
	}
}
