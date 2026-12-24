package patch

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// text is a patch around lines.
func text(lines ...string) string {
	return "*** Begin Patch\n" + strings.Join(lines, "\n") + "\n*** End Patch"
}

func TestParse(t *testing.T) {
	ctx := func(s string) Line { return Line{Op: ' ', Text: s} }
	del := func(s string) Line { return Line{Op: '-', Text: s} }
	add := func(s string) Line { return Line{Op: '+', Text: s} }
	tests := []struct {
		name  string
		patch string
		want  []File
	}{
		{"the three actions", text("*** Add File: a", "+one", "+", "+two", "*** Delete File: b", "*** Update File: c", "@@", "-x", "+y"), []File{
			{Action: Add, Path: "a", Content: "one\n\ntwo\n", Line: 2},
			{Action: Delete, Path: "b", Line: 6},
			{Action: Update, Path: "c", Line: 7, Chunks: []Chunk{{Lines: []Line{del("x"), add("y")}}}},
		}},
		{"two adds keep their own text", text("*** Add File: a", "+one", "*** Add File: b", "+two"), []File{
			{Action: Add, Path: "a", Content: "one\n", Line: 2},
			{Action: Add, Path: "b", Content: "two\n", Line: 4},
		}},
		{"an empty file", text("*** Add File: a"), []File{{Action: Add, Path: "a", Line: 2}}},
		{"no @@ before the first chunk", text("*** Update File: c", " a", "-b"), []File{
			{Action: Update, Path: "c", Line: 2, Chunks: []Chunk{{Lines: []Line{ctx("a"), del("b")}}}},
		}},
		{"several chunks, the last at the end", text("*** Update File: c", "@@ func f() {", "-a", "@@", "-b", "*** End of File", ""), []File{
			{Action: Update, Path: "c", Line: 2, Chunks: []Chunk{
				{Under: []string{"func f() {"}, Lines: []Line{del("a")}},
				{Lines: []Line{del("b")}, AtEnd: true},
			}},
		}},
		{"@@ lines one below the other", text("*** Update File: c", "@@ class A", "@@   def f():", "-a"), []File{
			{Action: Update, Path: "c", Line: 2, Chunks: []Chunk{{Under: []string{"class A", "  def f():"}, Lines: []Line{del("a")}}}},
		}},
		{"a new name", text("*** Update File: c", "*** Move to: d"), []File{{Action: Update, Path: "c", MoveTo: "d", Line: 2}}},
		{"an empty line is context, and remembered as bare", text("*** Update File: c", "@@", "-a", "", " "), []File{
			{Action: Update, Path: "c", Line: 2, Chunks: []Chunk{{Lines: []Line{del("a"), {Op: ' ', Bare: true}, ctx("")}}}},
		}},
		{"a patch of a file about patches", text("*** Update File: doc", "@@", " *** Update File: x", " @@", "-*** End Patch", "+*** Add File: y"), []File{
			{Action: Update, Path: "doc", Line: 2, Chunks: []Chunk{{Lines: []Line{
				ctx("*** Update File: x"), ctx("@@"), del("*** End Patch"), add("*** Add File: y")}}}},
		}},
		{"a heredoc around it", "<<'EOF'\n" + text("*** Delete File: b") + "\nEOF\n", []File{{Action: Delete, Path: "b", Line: 2}}},
		{"spaces around the headers, CRLF", " *** Begin Patch \r\n  *** Update File: c  \r\n@@\r\n-a\r\n *** End Patch\r\n", []File{
			{Action: Update, Path: "c", Line: 2, Chunks: []Chunk{{Lines: []Line{del("a")}}}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse(tt.patch)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(p.Files, tt.want) {
				t.Errorf("Parse:\n got %+v\nwant %+v", p.Files, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	const headers = " is not a valid hunk header. Valid hunk headers: " +
		"'*** Add File: {path}', '*** Delete File: {path}', '*** Update File: {path}'"
	tests := []struct{ name, patch, want string }{
		{"nothing", "", "invalid patch: The first line of the patch must be '*** Begin Patch'"},
		{"one line", "*** Begin Patch", "invalid patch: The last line of the patch must be '*** End Patch'"},
		{"cut off", "*** Begin Patch\n*** Update File: c\n@@\n-a", "invalid patch: The last line of the patch must be '*** End Patch'"},
		{"no file", "*** Begin Patch\n*** End Patch", "invalid patch: it changes no files"},
		{"no such header", text("*** Frobnicate File: foo"), "invalid hunk at line 2, '*** Frobnicate File: foo'" + headers},
		{"a header with no path", text("*** Add File: "), "invalid hunk at line 2, '*** Add File:'" + headers},
		{"an added file without +", text("*** Add File: a", "one"), "invalid hunk at line 3, 'one'" + headers},
		{"an update of nothing", text("*** Update File: c", "*** Delete File: b"), "invalid hunk at line 2, Update file hunk for path 'c' is empty"},
		{"a chunk of nothing", text("*** Update File: c", "@@ f"), "invalid hunk at line 4, Update hunk does not contain any lines"},
		{"an end of file of nothing", text("*** Update File: c", "@@", "*** End of File"), "invalid hunk at line 4, Update hunk does not contain any lines"},
		{"a line that says not what it is", text("*** Update File: c", "@@", "-a", "b"),
			"invalid hunk at line 5, Unexpected line found in update hunk: 'b'. Every line should start with ' ' (context line), '+' (added line), or '-' (removed line)"},
		{"a line after the end of the file", text("*** Update File: c", "-a", "*** End of File", "-b"),
			"invalid hunk at line 5, Expected update hunk to start with a @@ context marker, got: '-b'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(tt.patch); err == nil || err.Error() != tt.want {
				t.Errorf("Parse:\n got %v\nwant %s", err, tt.want)
			}
		})
	}
}

// The three of Codex's scenarios whose patch is no patch are refused here;
// the others parse (testdata/README.md says where they are from).
func TestParseScenarios(t *testing.T) {
	refused := map[string]bool{"005_rejects_empty_patch": true, "008_rejects_empty_update_hunk": true, "013_rejects_invalid_hunk_header": true}
	files, err := filepath.Glob("testdata/scenarios/*/patch.txt")
	if err != nil || len(files) != 25 {
		t.Fatalf("%d scenarios, want 25 (%v)", len(files), err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(filepath.Dir(file))
		if _, err := Parse(string(data)); (err != nil) != refused[name] {
			t.Errorf("%s: %v", name, err)
		}
	}
}
