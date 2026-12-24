package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestModelMessages: an entry's prefixes are read, null and left out are
// none, and what kcodex does not read is let through. Written out and read
// back, as the cache does (Lesson 34), they are the same; a copy of the
// entry has its own.
func TestModelMessages(t *testing.T) {
	const key = "functions_namespace_functions_description_prefixes"
	for _, tt := range []struct {
		field string
		want  map[string]string
	}{
		{``, nil},
		{`, "model_messages": null`, nil},
		{`, "model_messages": {"instructions_template": "You are …", "tools": null}`, nil},
		{`, "model_messages": {"tools": {"` + key + `": null}}`, nil},
		{`, "model_messages": {"tools": {"code_mode": {"exec": {"description": "…"}}, "` + key + `": {"apply_patch": "Use it."}}}`,
			map[string]string{"apply_patch": "Use it."}},
	} {
		c, err := ParseCatalog([]byte(`{"models": [` + entryJSON(tt.field) + `]}`))
		if err != nil {
			t.Errorf("%s: %v", tt.field, err)
			continue
		}
		m := c.Models[0]
		if got := m.ModelMessages.Tools.Prefixes; !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: read as %v", tt.field, got)
		}
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseCatalog(b); err != nil || !reflect.DeepEqual(back, c) {
			t.Errorf("%s: read back as %+v, %v", tt.field, back, err)
		}
		if tt.want != nil {
			m.clone().ModelMessages.Tools.Prefixes["apply_patch"] = "changed"
			if m.ModelMessages.Tools.Prefixes["apply_patch"] != "Use it." {
				t.Error("the copy shares the prefixes")
			}
		}
	}
}
