package models

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestChoose: whose words, when the entry has none, has nothing in them, or
// has too much. What is not used is not cut to fit either.
func TestChoose(t *testing.T) {
	text := func(s string) *string { return &s }
	const own = "自带的"
	for _, tt := range []struct {
		name  string
		rule  Rule
		entry *string
		want  Words
		err   string
	}{
		{"none", Rule{Max: 9}, nil, Words{Text: own}, ""},
		{"some", Rule{Max: 9}, text("目录的"), Words{"目录的", true}, ""},
		{"the same as our own", Rule{}, text(own), Words{own, true}, ""},
		{"one byte too many", Rule{Max: 9}, text("目录的。"[:9] + "!"), Words{Text: own}, "k has 10 bytes, more than 9"},
		{"any length", Rule{}, text(strings.Repeat("长", 9000)), Words{strings.Repeat("长", 9000), true}, ""},
		{"empty", Rule{Max: 9}, text(""), Words{Text: own}, "k has nothing in it"},
		{"space", Rule{Max: 9}, text(" \n\t"), Words{Text: own}, "k has nothing in it"},
		{"empty, and meant", Rule{Blank: true}, text(""), Words{"", true}, ""},
		{"space, and meant", Rule{Blank: true}, text("\n"), Words{"\n", true}, ""},
		{"with space around it", Rule{Max: 9}, text(" 好 "), Words{" 好 ", true}, ""},
	} {
		got, err := tt.rule.Choose("k", tt.entry, own)
		said := ""
		if err != nil {
			said = err.Error()
		}
		if got != tt.want || said != tt.err {
			t.Errorf("%s: %+v, %q; want %+v, %q", tt.name, got, said, tt.want, tt.err)
		}
	}
}

// TestContentFilterGuidanceKey: the key is Codex's, null is none, and
// written out and read back it is the same.
func TestContentFilterGuidanceKey(t *testing.T) {
	for field, want := range map[string]string{
		``:                       "null",
		`, "model_messages": {}`: "null",
		`, "model_messages": {"content_filter_guidance": null}`:    "null",
		`, "model_messages": {"content_filter_guidance": ""}`:      `""`,
		`, "model_messages": {"content_filter_guidance": "别再试了。"}`: `"别再试了。"`,
	} {
		c, err := ParseCatalog([]byte(`{"models": [` + entryJSON(field) + `]}`))
		if err != nil {
			t.Errorf("%s: %v", field, err)
			continue
		}
		if got := quote(c.Models[0].ModelMessages.ContentFilterGuidance); got != want {
			t.Errorf("%s: read as %s", field, got)
		}
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseCatalog(b); err != nil || !reflect.DeepEqual(back, c) {
			t.Errorf("%s: written out and read back: %s, %v", field, b, err)
		}
	}
}
