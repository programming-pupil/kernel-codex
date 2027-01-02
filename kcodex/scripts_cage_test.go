package kcodex

import (
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestScriptHostUnheld: this program starts in its cage, or somebody hears that it does not. Somebody else's may have a
// reason not to, and runs without. Lesson 120.
func TestScriptHostUnheld(t *testing.T) {
	reg, err := tools.NewRegistry(tools.CodeMode())
	if err != nil {
		t.Fatal(err)
	}
	was := servesScripts.Swap(true) // as in a program whose main calls ServeScripts; this one does (scripts_test.go)
	defer servesScripts.Store(was)
	if cage.Here().Err == nil {
		if h, warning, err := scriptHost("", reg, cage.Bare); err != nil || warning != "" || h == nil || h.Around == nil {
			t.Errorf("as it is: %v, %q, %v", h, warning, err)
		}
	}
	broken := func(string) []string { return []string{"/usr/bin/false"} }
	if h, warning, err := scriptHost("", reg, broken); err != nil || !strings.Contains(warning, "exit status 1), so it runs without") || h.Around != nil {
		t.Errorf("ours: %v, %q, %v", h, warning, err)
	}
	if h, warning, err := scriptHost(os.Args[0], reg, broken); err != nil || warning != "" || h.Around != nil {
		t.Errorf("somebody else's: %v, %q, %v", h, warning, err)
	}
}
