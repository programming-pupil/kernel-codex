package oss_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/oss"
)

// TestParseVersion: three numbers, a pre-release; a "v", spaces and build
// metadata let go; anything else is no version.
func TestParseVersion(t *testing.T) {
	for _, c := range []struct {
		in   string
		want oss.Version
	}{
		{"0.13.4", oss.Version{Minor: 13, Patch: 4}},
		{"v0.40.18", oss.Version{Minor: 40, Patch: 18}},
		{" 0.13.4\n", oss.Version{Minor: 13, Patch: 4}},
		{"0.13.4-rc0", oss.Version{Minor: 13, Patch: 4, Pre: "rc0"}},
		{"1.2.3+build.5", oss.Version{Major: 1, Minor: 2, Patch: 3}},
		{"0.0.0", oss.Version{}},
	} {
		if got, err := oss.ParseVersion(c.in); err != nil || got != c.want {
			t.Errorf("ParseVersion(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", "0.13", "0.13.4.1", "01.2.3", "-1.2.3", "+1.2.3", "0.13.4-", "a.b.c", "0.13.x"} {
		if got, err := oss.ParseVersion(in); err == nil {
			t.Errorf("ParseVersion(%q) = %v, want an error", in, got)
		}
	}
}

// TestVersionCompare: numbers as numbers, not strings: 0.9.0 comes
// before 0.13.4, though "0.9.0" > "0.13.4". A pre-release comes before
// its release; the list is semver.org's, rule 11.
func TestVersionCompare(t *testing.T) {
	order := []string{"0.9.0", "0.13.3", "0.13.4-rc0", "0.13.4-rc1", "0.13.4", "0.14.0", "1.0.0-alpha", "1.0.0-alpha.1",
		"1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.10.0"}
	for i, a := range order {
		for j, b := range order {
			va, _ := oss.ParseVersion(a)
			vb, _ := oss.ParseVersion(b)
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := va.Compare(vb); got != want {
				t.Errorf("%s vs %s: %d, want %d", a, b, got, want)
			}
		}
	}
}

// TestSupportsResponses: Codex's cases (ollama/src/lib.rs): 0.0.0, which
// is Ollama built from source, and 0.13.4 on; 0.13.3 no. And two more:
// 0.9.0, and the release candidate before 0.13.4.
func TestSupportsResponses(t *testing.T) {
	for in, want := range map[string]bool{"0.0.0": true, "0.13.3": false, "0.13.4": true, "0.14.0": true,
		"0.40.18": true, "0.9.0": false, "0.13.4-rc0": false, "1.0.0": true} {
		v, err := oss.ParseVersion(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := oss.SupportsResponses(v); got != want {
			t.Errorf("SupportsResponses(%s) = %v, want %v", in, got, want)
		}
	}
}
