package fragment_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// TestTell: told once, told again only when it is another, and told that there
// is none only to a model that was told some.
func TestTell(t *testing.T) {
	words := func(s string) fragment.Words {
		w := fragment.Words{Gone: "没了"}
		if s != "" {
			w.First, w.Next = s, "换成 "+s
		}
		return w
	}
	var items []codexapi.Item
	for i, tt := range []struct{ now, want string }{
		{"", ""}, {"甲", "甲"}, {"甲", ""}, {"乙", "换成 乙"}, {"乙", ""}, {"甲", "换成 甲"}, {"", "没了"}, {"", ""}, {"甲", "甲"}, {"甲", ""},
	} {
		it, ok := words(tt.now).Tell(items, fragment.CurrentTime)
		if ok != (tt.want != "") {
			t.Fatalf("%d: %q: told %v", i, tt.now, ok)
		}
		if !ok {
			continue
		}
		if got, _ := fragment.Body(fragment.CurrentTime, it.Content[0].Text); got != tt.want {
			t.Errorf("%d: %q: told %q, want %q", i, tt.now, got, tt.want)
		}
		items = append(items, it, codexapi.UserMessage("好"))
	}
}
