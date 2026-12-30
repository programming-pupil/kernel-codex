package fragment_test

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 87.

// A Kind that is not in the books is one kcodex does not know again, and says
// once more before every request, or takes for the user's: each has a name of
// its own, for good, and somebody whose words it is.
func TestNames(t *testing.T) {
	form := regexp.MustCompile(`^[a-z_]+\.[a-z_]+$`)
	seen := map[string]fragment.Kind{}
	for _, s := range fragment.All() {
		if !form.MatchString(s.Name) {
			t.Errorf("%s: called %q, want <feature>.<name>", s.Kind, s.Name)
		}
		if other, ok := seen[s.Name]; ok {
			t.Errorf("%s and %s are both called %q", s.Kind, other, s.Name)
		}
		seen[s.Name] = s.Kind
		it := fragment.New(s.Kind, "好")
		if len(it.Notes) != 1 || it.Notes[0].Kind != s.Name || it.Notes[0].By.Type == "" || it.Notes[0].By.Type == codexapi.ByUnknown {
			t.Errorf("%s: noted as %+v, want its name, and whose words they are", s.Kind, it.Notes)
		}
	}
}

// What a program brings is noted under its key, as the program's: not as
// kcodex's, whatever the key, and not as the user's.
func TestHostNoted(t *testing.T) {
	for _, trusted := range []bool{true, false} {
		for _, key := range []string{"ticket", "user.text", "environments.environment_context"} {
			it := fragment.HostContext(key, "登录页打不开", trusted)
			if k, ok := fragment.HostKey(it); !ok || k != key || it.Notes[0].By.Type != codexapi.ByProgram {
				t.Errorf("%s: noted as %+v", key, it.Notes)
			}
			if k, ok := fragment.KindOf(it); ok {
				t.Errorf("%s: taken for %s", key, k)
			}
			got, _ := json.Marshal(it)
			it.Notes = nil
			if want, _ := json.Marshal(it); string(got) != string(want) {
				t.Errorf("%s: the note is sent: %s", key, got)
			}
			if k, ok := fragment.HostKey(it); ok {
				t.Errorf("the user typing the same words brings %s", k)
			}
		}
	}
}
