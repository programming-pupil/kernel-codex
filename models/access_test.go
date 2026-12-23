package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestAccessPrograms: a catalog entry's available_access_programs, read as
// Codex reads it: programs kcodex does not know are left out, not an
// error; an availability it does not know is "default"; an empty list is
// not the same as none at all. Daybreak is Blue before Red, whatever the
// order; Standard only if listed. Lesson 37.
func TestAccessPrograms(t *testing.T) {
	tests := []struct {
		name, field            string
		nilWant                bool
		cyber                  []string
		availability           string
		daybreak, standardWant string
	}{
		{"not said", ``, true, nil, "", "", ""},
		{"null", `, "available_access_programs": null`, true, nil, "", "", ""},
		{"empty", `, "available_access_programs": {"cyber": []}`, false, []string{}, "default", "", ""},
		{"all, red first", `, "available_access_programs": {"cyber": ["standard", "daybreak_red", "future_program", "daybreak_blue"], "daybreak_availability": "available"}`,
			false, []string{"standard", "daybreak_red", "daybreak_blue"}, "available", "daybreak_blue", "standard"},
		{"red only", `, "available_access_programs": {"cyber": ["daybreak_red"], "daybreak_availability": "enrollment_required"}`,
			false, []string{"daybreak_red"}, "enrollment_required", "daybreak_red", ""},
		{"standard only", `, "available_access_programs": {"cyber": ["standard"], "daybreak_availability": "something_new"}`,
			false, []string{"standard"}, "default", "", "standard"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := ParseCatalog([]byte(`{"models": [` + entryJSON(tt.field) + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			a := c.Models[0].AvailableAccessPrograms
			if tt.nilWant {
				if a != nil {
					t.Fatalf("got %+v, want none", a)
				}
				return
			}
			if a == nil || !reflect.DeepEqual(a.Cyber, tt.cyber) || a.DaybreakAvailability != tt.availability {
				t.Fatalf("got %+v, want %q, %q", a, tt.cyber, tt.availability)
			}
			if a.Daybreak() != tt.daybreak || a.Standard() != tt.standardWant {
				t.Fatalf("Daybreak %q, Standard %q", a.Daybreak(), a.Standard())
			}
		})
	}
}

// TestAccessProgramsNoCyber: an entry whose available_access_programs has
// no list of programs, or null, is a catalog not read, as in Codex.
func TestAccessProgramsNoCyber(t *testing.T) {
	for _, field := range []string{`{}`, `{"cyber": null}`, `{"cyber": "standard"}`} {
		if _, err := ParseCatalog([]byte(`{"models": [` + entryJSON(`, "available_access_programs": `+field) + `]}`)); err == nil {
			t.Errorf("%s: read", field)
		}
	}
}

// TestAccessProgramsKept: written out and read back, as the cache does
// (Lesson 34), the entry keeps its programs; a copy of the catalog has a
// list of its own.
func TestAccessProgramsKept(t *testing.T) {
	c, err := ParseCatalog([]byte(`{"models": [` + entryJSON(`, "available_access_programs": {"cyber": ["standard", "daybreak_blue"]}`) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseCatalog(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Models[0].AvailableAccessPrograms, c.Models[0].AvailableAccessPrograms) {
		t.Fatalf("read back %+v", back.Models[0].AvailableAccessPrograms)
	}
	cp := c.Models[0].clone()
	cp.AvailableAccessPrograms.Cyber[0] = "changed"
	if c.Models[0].AvailableAccessPrograms.Cyber[0] != "standard" {
		t.Fatal("the copy shares the list")
	}
}
