package config

import (
	"path/filepath"
	"testing"
)

// TestInstructionsFileOfAProject: a project may put its own file in place of
// the system prompt, once the user trusts it, and not before. Codex lets it
// too: the key is not among those denied to projects. Lesson 78.
func TestInstructionsFileOfAProject(t *testing.T) {
	r := newRepo(t)
	write(t, filepath.Join(r.root, ".kcodex"), FileName, "model_instructions_file = \"prompt.md\"\n")
	file := func() string {
		t.Helper()
		v, err := r.load(r.sub).Values()
		if err != nil {
			t.Fatal(err)
		}
		return v.ModelInstructionsFile
	}
	if got := file(); got != "" {
		t.Errorf("a project nobody trusts set it to %s", got)
	}
	r.user("[projects.%ROOT%]\ntrust_level = \"trusted\"\n")
	if got, want := file(), filepath.Join(r.root, ".kcodex", "prompt.md"); got != want {
		t.Errorf("a trusted project set it to %q, want %q", got, want)
	}
}
