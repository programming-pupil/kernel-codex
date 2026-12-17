package ids

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestUUIDs: both kinds are UUIDs with their version and the RFC's
// variant; no two alike. Lesson 30.
func TestUUIDs(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		for _, c := range []struct {
			id      string
			version byte
		}{{NewV4(), '4'}, {NewV7(), '7'}} {
			if !Valid(c.id) || c.id[14] != c.version || !strings.ContainsRune("89ab", rune(c.id[19])) || c.id != strings.ToLower(c.id) {
				t.Fatalf("%q: not a version %c UUID", c.id, c.version)
			}
			if seen[c.id] {
				t.Fatalf("%q twice", c.id)
			}
			seen[c.id] = true
		}
	}
}

// TestV7Order: a v7 made later sorts after; its first 48 bits are the
// time in milliseconds.
func TestV7Order(t *testing.T) {
	at := time.UnixMilli(0x0193_a1b2_c3d4)
	var got []string
	for i := range 5 {
		got = append(got, newV7(at.Add(time.Duration(i)*time.Millisecond)))
	}
	if !slices.IsSorted(got) || !strings.HasPrefix(got[0], "0193a1b2-c3d4-7") {
		t.Errorf("got %q", got)
	}
}

func TestValid(t *testing.T) {
	for s, want := range map[string]bool{
		"0193a1b2-c3d4-7e5f-8a6b-1c2d3e4f5a6b":  true,
		"0193A1B2-C3D4-7E5F-8A6B-1C2D3E4F5A6B":  true,
		"0193a1b2c3d47e5f8a6b1c2d3e4f5a6b":      false,
		" 0193a1b2-c3d4-7e5f-8a6b-1c2d3e4f5a6b": false,
		"0193a1b2-c3d4-7e5f-8a6b-1c2d3e4f5a6g":  false,
		"":                                      false,
	} {
		if Valid(s) != want {
			t.Errorf("Valid(%q) = %t", s, !want)
		}
	}
}
