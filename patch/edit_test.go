package patch

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/wash"
)

// chunks are the changes of a patch of one file, f.
func chunks(t *testing.T, lines ...string) []Chunk {
	t.Helper()
	p, err := Parse(text(append([]string{"*** Update File: f"}, lines...)...))
	if err != nil {
		t.Fatal(err)
	}
	return p.Files[0].Chunks
}

const twoClasses = "class A:\n  def f():\n    pass\nclass B:\n  def f():\n    pass\n"

func TestEdit(t *testing.T) {
	tests := []struct {
		name   string
		before string
		patch  []string
		after  string
		notes  string // "": none
	}{
		// The four levels.
		{"exact", "a\nb\nc\n", []string{"@@", " a", "-b", "+B", " c"}, "a\nB\nc\n", ""},
		{"spaces at the end", "a  \nb\t\nc\n", []string{"@@", " a", "-b", "+B", " c"}, "a  \nB\nc\n", ""},
		{"the file has more indentation", "def f(x):\n    if x:\n        y = 1\n        return y\n    return 0\n",
			[]string{"@@", " if x:", "-    y = 1", "+    y = 2", "+", "+    z = 3", "     return y"},
			"def f(x):\n    if x:\n        y = 2\n\n        z = 3\n        return y\n    return 0\n",
			"f, line 2: found without regard to the indentation; the added lines were given the file's."},
		{"the patch has more indentation", "a\n  b\n", []string{"@@", "     a", "-      b", "+      c"}, "a\n  c\n",
			"f, line 1: found without regard to the indentation; the added lines were given the file's."},
		{"tabs in the file, spaces in the patch", "if x {\n\t\ty()\n}\n", []string{"@@", " if x {", "-    y()", "+    z()"},
			"if x {\n    z()\n}\n",
			"f, line 1: found without regard to the indentation, which differs by more than one step; the added lines are as you wrote them, check their indentation."},
		{"typographic characters", "it’s – “ok”\nnext\n", []string{"@@", " it's - \"ok\"", "-next", "+last"}, "it’s – “ok”\nlast\n",
			"f, line 1: the file has typographic quotes, dashes or spaces where the patch has plain ones; the added lines are as you wrote them."},
		{"nothing added, nothing to say", "    a\n    b\n", []string{"@@", "-b"}, "    a\n", ""},
		{"a closer match further down wins", "  a\nb\na\n", []string{"@@", "-a", "+A"}, "  a\nb\nA\n", ""},

		// Where to look.
		{"under a line", twoClasses, []string{"@@ class B:", "-    pass", "+    return"}, "class A:\n  def f():\n    pass\nclass B:\n  def f():\n    return\n", ""},
		{"under a line under a line", twoClasses, []string{"@@ class B:", "@@ def f():", "-    pass", "+    return"}, "class A:\n  def f():\n    pass\nclass B:\n  def f():\n    return\n", ""},
		{"the @@ line is the one that goes", twoClasses, []string{"@@ class A:", "@@ def f():", "-  def f():", "+  def g():"}, strings.Replace(twoClasses, "f()", "g()", 1), ""},
		{"only added lines, under a line", "def a():\n    pass\n\ndef b():\n    pass\n", []string{"@@ def a():", "+    print()"}, "def a():\n    print()\n    pass\n\ndef b():\n    pass\n", ""},
		{"only added lines", "a\nb\n", []string{"@@", "+c"}, "a\nb\nc\n", ""},
		{"only added lines, and a gap after them", "a\n\nb\n", []string{"@@", "+c", ""}, "a\n\nb\nc\n", ""},
		{"added between two empty lines", "a\nb\n\n\nc\n", []string{"@@ b", "", "+x", "", ""}, "a\nb\n\nx\n\nc\n", ""},
		{"added at the end under a line", "a\nb\n", []string{"@@ a", "+c", "*** End of File"}, "a\nb\nc\n", ""},
		{"at the end of the file", "x\ny\nx\n", []string{"@@", "-x", "+z", "*** End of File"}, "x\ny\nz\n", ""},
		{"from the top down", "a\nb\na\nb\n", []string{"@@", "-a", "+1", "@@", "-b", "+2", "@@", "-a", "+3"}, "1\n2\n3\nb\n",
			"f, line 2: the lines changed here were also at line 4, left as they were; if you meant another place, name what it is under with @@."},
		{"a change above, then lines at the end, then a change", "a\nb\nc\n", []string{"@@", "-a", "@@", "+z", "@@", "-c", "+C"}, "b\nC\nz\n", ""},

		// More than one place.
		{"the first of two places", "def a():\n    return 0\n\ndef b():\n    return 0\n", []string{"@@", "-    return 0", "+    return 1"},
			"def a():\n    return 1\n\ndef b():\n    return 0\n",
			"f, line 2: the lines changed here were also at line 5, left as they were; if you meant another place, name what it is under with @@."},
		{"every place, one after the other", "0\n0\n0\n", []string{"@@", "-0", "+1", "@@", "-0", "+1", "@@", "-0", "+1"}, "1\n1\n1\n", ""},
		{"many places", "0\n0\n0\n0\n0\n0\n", []string{"@@", "-0", "+1"}, "1\n0\n0\n0\n0\n0\n",
			"f, line 1: the lines changed here were also at lines 2, 3, 4 and 2 more, left as they were; if you meant another place, name what it is under with @@."},

		// Empty lines at the end of a chunk.
		{"a gap before the next header", "a\nb\n", []string{"@@", "-a", "+A", ""}, "A\nb\n", ""},
		{"an empty line that is there", "a\nb\n\na\nc\n", []string{"@@", " a", "-b", ""}, "a\n\na\nc\n", ""},
		{"an empty line that tells two places apart", "a\nb\na\n\nc\n", []string{"@@", "-a", "+A", ""}, "a\nb\nA\n\nc\n", ""},
		{"the end of the last line", "a\nb\n", []string{"@@", "-b", "+B", " "}, "a\nB\n", ""},

		// Line endings.
		{"CRLF", "a\r\nb\r\nc\r\n", []string{"@@", " a", "-b", "+B1", "+B2"}, "a\r\nB1\r\nB2\r\nc\r\n", ""},
		{"mixed", "a\r\nb\nc\rd\n", []string{"@@", " a", "-b", "+B", " c"}, "a\r\nB\r\nc\rd\n", ""},
		{"no newline at the end", "a\nb", []string{"@@", " a", "+x"}, "a\nx\nb\n", ""},
		{"a byte order mark", "\ufeffa\nb\n", []string{"@@", "-a", "+A"}, "\ufeffA\nb\n", ""},
		{"an empty file", "", []string{"@@", "+a"}, "a\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after, notes, err := edit("f", tt.before, chunks(t, tt.patch...))
			if err != nil {
				t.Fatal(err)
			}
			if after != tt.after {
				t.Errorf("edit:\n got %q\nwant %q", after, tt.after)
			}
			if got := strings.Join(notes, "\n"); got != tt.notes {
				t.Errorf("notes:\n got %s\nwant %s", got, tt.notes)
			}
		})
	}
}

func TestEditRefuses(t *testing.T) {
	tests := []struct {
		name   string
		before string
		patch  []string
		want   string
	}{
		{"not there", "a\nb\n", []string{"@@", "-x"}, "Failed to find expected lines in f:\nx"},
		{"no such @@ line", "a\nb\n", []string{"@@ x", "-a"}, "Failed to find context 'x' in f"},
		{"most of it is there", "a\nb = 2\nc\nd\n", []string{"@@", " a", "-b = 1", "+b = 3", " c"},
			"Failed to find expected lines in f:\na\nb = 1\nc\nLine 1 on comes closest, but line 2 is not\nb = 1\nbut\nb = 2"},
		{"above the change before", "a\nb\nc\n", []string{"@@", "-c", "@@", "-a"},
			"Failed to find expected lines in f:\na\nThey are at line 1, but were looked for from line 4 on: below the change before, or the @@ line. Write the changes from the top of the file down"},
		{"not at the end", "a\nb\n", []string{"@@", "-a", "*** End of File"},
			"Failed to find expected lines in f:\na\nThey are at line 1, not at the end of the file"},
		{"the end of the file, which the change before took", "a\nb\n", []string{"@@", "-b", "+B", "@@", "-b", "+C", "*** End of File"},
			"Failed to find expected lines in f:\nb\nThey are at line 2, but were looked for from line 3 on: below the change before, or the @@ line. Write the changes from the top of the file down"},
		{"an empty line that is not there", "alpha\nnext\n", []string{"@@", "-alpha", "+changed", " "},
			"Failed to find expected lines in f:\nalpha\n\nLine 1 on comes closest, but line 2 is not\n\nbut\nnext"},
		{"several places, none of them exact", "if a:\n    go()\nif b:\n    go()\n", []string{"@@", "-go()", "+stop()"},
			"Failed to find expected lines in f:\ngo()\nNothing matches exactly. Without regard to indentation and typographic characters, " +
				"they are at lines 2 and 4: copy them from the file as they are, or name what they are under with @@"},
		{"past the end", "a\n", []string{"@@", " a", "-b", "-c"}, "Failed to find expected lines in f:\na\nb\nc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after, _, err := edit("f", tt.before, chunks(t, tt.patch...))
			if err == nil || err.Error() != tt.want {
				t.Errorf("edit: %q\n got %v\nwant %s", after, err, tt.want)
			}
		})
	}
}

// Lesson 93: a line that kcodex put where a file has the same one many times over
// is none of the file's, wherever in the patch it is.
func TestEditKnowsWhatIsKcodexs(t *testing.T) {
	row := "\t{open: true},\n"
	file := "var seats = []seat{\n" + strings.Repeat(row, 60) + "\t{open: false},\n}\n"
	read := wash.String(file)
	note := strings.TrimSuffix(wash.Note(1, 60), "\n")
	if want := "var seats = []seat{\n" + row + note + "\n\t{open: false},\n}\n"; read != want {
		t.Fatalf("the model reads %q", read)
	}
	for _, p := range [][]string{
		{"@@", " \t{open: true},", " " + note, "+\t{open: maybe},", " \t{open: false},"},
		{"@@", "-\t{open: true},", "-" + note},
		{"@@", " \t{open: false},", "+" + note},
	} {
		after, _, err := edit("seats.go", file, chunks(t, p...))
		if want := fmt.Sprintf("%q is not in seats.go. It is kcodex's, and says how often", note); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %q, %v", p, after, err)
		}
	}
	// Without it the patch is right: the line below the note is below the last row.
	after, _, err := edit("seats.go", file, chunks(t, "@@", " \t{open: true},", "+\t{open: maybe},", " \t{open: false},"))
	if want := strings.Replace(file, "\t{open: false}", "\t{open: maybe},\n\t{open: false}", 1); err != nil || after != want {
		t.Errorf("%v, %q", err, after)
	}
	// A file may have such a line.
	if after, _, err := edit("log", "a\n"+note+"\n", chunks(t, "@@", " "+note, "+b")); err != nil || after != "a\n"+note+"\nb\n" {
		t.Errorf("%v, %q", err, after)
	}
	// And a new file is not to have one.
	if _, err := Run(t.Context(), t.TempDir(), "*** Begin Patch\n*** Add File: x\n+a\n+"+note+"\n*** End Patch"); err == nil || !strings.Contains(err.Error(), " is not in x. It is kcodex's") {
		t.Errorf("%v", err)
	}
}
