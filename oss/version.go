package oss

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
)

// Version is a server's version, as semver has it: 0.13.4, 0.13.4-rc0.
// Codex parses Ollama's with the semver crate; Go's library has no
// semver, and two versions are not two strings: "0.9.0" > "0.13.4" as
// strings, and 0.9.0 is the older one. Lesson 28.
type Version struct {
	Major, Minor, Patch int
	// Pre is the pre-release, after the "-": "rc0". A pre-release comes
	// before its release: 0.13.4-rc0 < 0.13.4.
	Pre string
}

// ParseVersion reads a version: three numbers, a pre-release after a "-"
// if any; a "v" before it, spaces around it and build metadata after a
// "+" are let go.
func ParseVersion(s string) (Version, error) {
	text := strings.TrimPrefix(strings.TrimSpace(s), "v")
	text, _, _ = strings.Cut(text, "+")
	core, pre, hasPre := strings.Cut(text, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 || hasPre && pre == "" {
		return Version{}, fmt.Errorf("version %q: want MAJOR.MINOR.PATCH", s)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || p != strconv.Itoa(v) { // no sign, no leading 0
			return Version{}, fmt.Errorf("version %q: want MAJOR.MINOR.PATCH", s)
		}
		n[i] = v
	}
	return Version{Major: n[0], Minor: n[1], Patch: n[2], Pre: pre}, nil
}

// String is the version as written: 0.13.4, 0.13.4-rc0.
func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Compare is -1 if v comes before w, 0 if they are the same, +1 if it
// comes after: the numbers first, one by one, as numbers; then a
// pre-release before none, and two pre-releases part by part, numbers
// before words (semver.org, rule 11).
func (v Version) Compare(w Version) int {
	if c := cmp.Or(cmp.Compare(v.Major, w.Major), cmp.Compare(v.Minor, w.Minor), cmp.Compare(v.Patch, w.Patch)); c != 0 {
		return c
	}
	switch {
	case v.Pre == w.Pre:
		return 0
	case v.Pre == "":
		return 1
	case w.Pre == "":
		return -1
	}
	a, b := strings.Split(v.Pre, "."), strings.Split(w.Pre, ".")
	for i := range min(len(a), len(b)) {
		x, xErr := strconv.Atoi(a[i])
		y, yErr := strconv.Atoi(b[i])
		var c int
		switch {
		case xErr == nil && yErr == nil:
			c = cmp.Compare(x, y)
		case xErr == nil:
			c = -1
		case yErr == nil:
			c = 1
		default:
			c = strings.Compare(a[i], b[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// MinOllama is the first Ollama Codex takes: its Responses API. Codex's
// (min_responses_version in ollama/src/lib.rs). Ollama's docs say the
// API came with 0.13.3.
var MinOllama = Version{Major: 0, Minor: 13, Patch: 4}

// SupportsResponses reports whether an Ollama of version v speaks the
// Responses API: MinOllama or newer, or 0.0.0, which is Ollama built from
// its source. Its code says 0.0.0; a release has its number put in as it
// is built (go build -ldflags "-X …/version.Version=…").
func SupportsResponses(v Version) bool {
	return v == Version{} || v.Compare(MinOllama) >= 0
}
