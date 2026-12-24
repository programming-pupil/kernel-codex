// Package patch reads patches in the format of Codex's apply_patch tool,
// and applies them to files. Lesson 55 starts it.
//
// The format is a diff without line numbers, written for models. A model
// counts lines badly but copies them well, so a change is found by the
// lines around it:
//
//	*** Begin Patch
//	*** Update File: src/app.py
//	@@ def greet():
//	-    print("Hi")
//	+    print("Hello, world!")
//	*** Add File: hello.txt
//	+Hello world
//	*** Delete File: obsolete.txt
//	*** End Patch
//
// Parse turns the text into a Patch. Codex's counterpart is the crate
// codex-apply-patch, whose parser.rs has the grammar.
package patch

import "strings"

// Patch is a patch, parsed: what to do to which files, in the order the
// model wrote it. No file has been looked at yet.
type Patch struct {
	Files []File
}

// String is p in one line, the files it is about: "M a.go, M b.go -> c.go,
// D d.go".
func (p *Patch) String() string {
	var list []string
	for _, f := range p.Files {
		s := string(f.Action) + " " + f.Path
		if f.MoveTo != "" {
			s += " -> " + f.MoveTo
		}
		list = append(list, s)
	}
	return strings.Join(list, ", ")
}

// Action is what a patch does to a file. Its letter is the one the answer
// to the model starts the file's line with.
type Action byte

const (
	Add    Action = 'A'
	Delete Action = 'D'
	Update Action = 'M'
)

// File is what a patch does to one file.
type File struct {
	Action  Action
	Path    string  // as the model wrote it
	MoveTo  string  // Update: the file's new path; "": it stays
	Content string  // Add: the whole file
	Chunks  []Chunk // Update: the changes, from the top of the file down
	Line    int     // where in the patch, for the errors: 1 is *** Begin Patch
}

// Chunk is one change to a file: some lines of it, and what they become.
type Chunk struct {
	// Under are the lines after "@@": the chunk is below them, looked for
	// one after the other (a class, then a method of it).
	Under []string
	Lines []Line
	// AtEnd says the chunk's lines are the last ones of the file
	// ("*** End of File").
	AtEnd bool
}

// Line is one line of a chunk. Codex keeps two lists, the old lines and
// the new, and the indices of the context lines in both; one list of
// lines that say what they are has the same in it.
type Line struct {
	Op   byte // ' ': context, stays; '-': goes; '+': comes
	Text string
	// Bare is a context line the patch has as an empty line, without the
	// space it should start with: an empty line of the file, or a gap the
	// model left between two changes.
	Bare bool
}
