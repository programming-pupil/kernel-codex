package approval

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
)

// TestKeysBeyond: who agreed to a file from now on, when the permissions let it be written, has not agreed to it
// once they do not, for they were not told. Lesson 118.
func TestKeysBeyond(t *testing.T) {
	r := Request{Kind: Patch, Paths: []string{"/w/a", "/w/b"}}
	shut, twin := r, r
	shut.Beyond = []access.Verdict{{What: access.Write, Path: "/w/a", Line: access.Line{At: access.Workspace, Sub: "a", Mode: access.Read}}}
	twin.Beyond = []access.Verdict{{What: access.Write, Path: "/w/a", Names: 2}}
	was := r.Keys()
	for _, now := range []Request{shut, twin} {
		if ks := now.Keys(); len(ks) != 2 || ks[0] == was[0] || ks[1] != was[1] {
			t.Errorf("%q, and before it was so %q", ks, was)
		}
	}
	if shut.Keys()[0] == twin.Keys()[0] {
		t.Errorf("one key for two reasons: %q", shut.Keys()[0])
	}
}
