package fragment_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestFilterWords: an entry's words take the place of kcodex's, up to 512
// bytes; the marks and the role stay. Lesson 79.
func TestFilterWords(t *testing.T) {
	for _, tt := range []struct {
		entry   string
		catalog bool
		err     string
	}{
		{"到此为止。", true, ""},
		{strings.Repeat("a", 512), true, ""},
		{strings.Repeat("a", 513), false, "content_filter_guidance has 513 bytes, more than 512"},
		{"", false, "content_filter_guidance has nothing in it"},
	} {
		m := models.Info{ModelMessages: models.ModelMessages{ContentFilterGuidance: &tt.entry}}
		w, err := fragment.FilterWords(m)
		if want := tt.entry; tt.catalog && w.Text != want || !tt.catalog && w.Text != fragment.ContentFilterGuidance || w.Catalog != tt.catalog {
			t.Errorf("%.9q…: %+v", tt.entry, w)
		}
		if said := errText(err); said != tt.err {
			t.Errorf("%.9q…: error %q, want %q", tt.entry, said, tt.err)
		}
	}
	if w, err := fragment.FilterWords(models.Info{}); err != nil || w.Catalog || w.Text != fragment.ContentFilterGuidance {
		t.Errorf("no words: %+v, %v", w, err)
	}
	it := fragment.FilteredSaying("到此为止。")
	if it.Role != "developer" || it.Content[0].Text != "<content_filter_guidance>\n到此为止。\n</content_filter_guidance>" {
		t.Errorf("%s %q", it.Role, it.Content)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TestKeys: each key a Spec names is one kcodex reads in an entry: a key
// nothing reads would be a promise to whoever writes the catalog.
func TestKeys(t *testing.T) {
	n := 0
	for _, s := range fragment.All() {
		if s.Key == "" {
			continue
		}
		n++
		var m models.ModelMessages
		entry := `{"` + strings.ReplaceAll(s.Key, ".", `":{"`) + `":"好"}` + strings.Repeat("}", strings.Count(s.Key, "."))
		if err := json.Unmarshal([]byte(entry), &m); err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(m); string(b) != entry {
			t.Errorf("%s: nothing reads %s", s.Kind, s.Key)
		}
	}
	if n != 3 {
		t.Errorf("%d kinds have a key, want 3", n)
	}
}
