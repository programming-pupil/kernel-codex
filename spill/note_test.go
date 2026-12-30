package spill

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestNotes: what a Note says of its file can be read back out of a result, however it was
// said, and wherever a script has put it. What only looks like one in part is none.
func TestNotes(t *testing.T) {
	k := Kept{Path: "/home/me/my outputs/id, for 1/3.txt", Lines: 4002, Bytes: 136_030, Of: 136_030}
	part := Kept{Path: "/home/me/my outputs/id, for 1/4.txt", Lines: 1, Bytes: 10, Of: 30, Why: fullError{what: "one output has at most %s, for safety: ask", n: 10}}
	for _, how := range []Reader{ByShell, ByReadFile} {
		for _, tt := range []struct {
			name string
			note string
			want Said
		}{
			{"all", k.Note(Part{}, how), Said{Path: k.Path, Lines: 4002}},
			{"as it was written", k.Note(Part{Washed: true}, how), Said{Path: k.Path, Lines: 4002}},
			{"a part", k.Note(Part{From: 5, To: 9}, how), Said{Path: k.Path, Lines: 4002}},
			{"a part, and more to come", k.Note(Part{From: 5, To: 9, More: true, Washed: true}, how), Said{Path: k.Path, Lines: 4002, Grows: true}},
			{"more to come", k.Note(Part{More: true}, how), Said{Path: k.Path, Lines: 4002, Grows: true}},
			{"the start", part.Note(Part{}, how), Said{Path: part.Path, Lines: 1, Start: true}},
		} {
			for in, text := range map[string]string{
				"last":       After("1\n2\n…3998 lines truncated…\n4002", tt.note),
				"in JSON":    fmt.Sprintf("Output:\n%q", tt.note+"\n"),
				"in between": "a\n" + tt.note + "\nb",
			} {
				if got := Notes(text); !slices.Equal(got, []Said{tt.want}) {
					t.Errorf("%s, %s: %+v, want %+v, of\n%s", tt.name, in, got, tt.want, text)
				}
			}
		}
	}
	both := k.Note(Part{}, ByShell) + "\n" + part.Note(Part{}, ByShell)
	for _, text := range []string{both, fmt.Sprintf("%q", both)} { // a script may print them on one line
		if two := Notes(text); len(two) != 2 || two[1].Path != part.Path {
			t.Errorf("of two: %+v, of\n%s", two, text)
		}
	}
	for _, none := range []string{"", "All of it is in the kitchen.", strings.TrimSuffix(k.Note(Part{}, ByShell), "."), NotAgain, Kept{Why: errors.New("no room")}.Note(Part{}, ByShell)} {
		if got := Notes(none); got != nil {
			t.Errorf("%q: %+v", none, got)
		}
	}
}
