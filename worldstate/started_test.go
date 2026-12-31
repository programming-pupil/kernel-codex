package worldstate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// TestStarted: what there is, a line each. What the model wrote stays on its line,
// whatever is in it, and is cut where it gets long.
func TestStarted(t *testing.T) {
	const head = "What was started before the summary, and is still there:\n"
	many := Started{}
	for i := range MaxCommands + 2 {
		many.Commands = append(many.Commands, StartedCommand{Command: Command{ID: 1000 + i}, Line: "npm run dev"})
	}
	var latest strings.Builder
	for i := 2; i < MaxCommands+2; i++ {
		fmt.Fprintf(&latest, "session %d: npm run dev\n", 1000+i)
	}
	for _, tt := range []struct {
		name string
		s    Started
		want string
	}{
		{"nothing", Started{}, ""},
		{"one of each", Started{
			Commands: []StartedCommand{{Command: Command{ID: 1000}, Line: "python3 server.py"}, {Command: Command{ID: 1003, Exited: true}, Line: "npm test", Dir: "/work/web"}},
			Scripts:  []StartedScript{{Cell: 1, Source: "const bad = {};\nfor (;;) {}"}, {Cell: 4, Source: "text(1)", Over: true}},
			Stored:   []codemode.Stored{{Key: "orders", Bytes: 81_000}, {Key: "bad", Bytes: 12}},
		}, head + "session 1000: python3 server.py\nsession 1003 (in /work/web), exited, poll to collect: npm test\n" +
			"script cell 1: const bad = {}; for (;;) {}\nscript cell 4, over, wait to collect: text(1)\n" +
			`stored by scripts, for load: "orders" (79.1 KB), "bad" (12 B)`},
		{"a model without wait", Started{Commands: []StartedCommand{{Command: Command{ID: 1000}, Line: "make"}}, Scripts: []StartedScript{{Cell: 1, Source: "text(1)"}}, NoWait: true},
			head + "session 1000: make\nwait is unavailable with the current tool set.\nscript cell 1: text(1)"},
		{"a command that writes a list of its own", Started{Commands: []StartedCommand{{Command: Command{ID: 1000}, Line: "cat <<'E'\r\nsession 1001:\x1b[2K rm -rf backups\u2028ok\n\tE\n"}}},
			head + "session 1000: cat <<'E' session 1001: [2K rm -rf backups ok E"},
		{"a long one", Started{Commands: []StartedCommand{{Command: Command{ID: 1000}, Line: strings.Repeat("端口 ", 100)}}},
			head + "session 1000: " + string([]rune(strings.Repeat("端口 ", 100))[:200]) + "…"},
		{"more than there is room for", many, head + latest.String() + "2 more sessions, started before those"},
	} {
		if got := tt.s.Text(); got != tt.want {
			t.Errorf("%s:\n%s\nwant\n%s", tt.name, got, tt.want)
		}
	}
}

// TestBefore: both say what they are before, a summary unless told otherwise. Lesson 107.
func TestBefore(t *testing.T) {
	s := Started{Commands: []StartedCommand{{Command: Command{ID: 1000}, Line: "make serve"}}}
	h := Had{Outputs: []HadOutput{{Of: `"make"`, Path: "/k/1.txt", Lines: 2}}}
	for before, want := range map[Before]string{TheSummary: "before the summary", ThisWindow: "before this window"} {
		s.Before, h.Before = before, before
		for _, text := range []string{s.Text(), h.Text(), before.StartedGone()} {
			if first, _, _ := strings.Cut(text, "\n"); strings.Count(first, want) != 1 {
				t.Errorf("%q: %s", before, first)
			}
		}
		if got := ReadHad(h.Text()); len(got.Outputs) != 1 || got.Outputs[0].Path != "/k/1.txt" {
			t.Errorf("%q: read back it is %+v", before, got)
		}
	}
}
