package config

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/imagegen"
)

// TestImageGen: [tools.image_gen] is read key by key, a flag over the
// file. Lesson 69.
func TestImageGen(t *testing.T) {
	o := adminHome(t, "[tools.image_gen]\nquality = \"low\"\nsize = \"1024x640\"\nmodel = \"m\"\n", "")
	for _, flag := range []string{"tools.image_gen.quality=high", "tools.image_gen.max_per_turn=3"} {
		f, err := ParseOverride(flag)
		if err != nil {
			t.Fatal(err)
		}
		o.Overrides = append(o.Overrides, f)
	}
	v, warnings := enforce(t, o)
	if want := (imagegen.Config{Model: "m", Quality: "high", Size: "1024x640", MaxPerTurn: 3}); v.ImageGen() != want || len(warnings) > 0 {
		t.Errorf("%+v, warnings %q", v.ImageGen(), warnings)
	}
}

// TestImageGenWrong: a value that cannot work is an error that says which
// file set it, whether or not the feature is on.
func TestImageGenWrong(t *testing.T) {
	for user, want := range map[string]string{
		`size = "big"`:      `tools.image_gen.size = "big" (user `,
		`max_per_turn = -1`: `tools.image_gen.max_per_turn = -1 (user `,
		`quality = "best"`:  `tools.image_gen.quality = "best" (user `,
	} {
		s, err := Load(adminHome(t, "[tools.image_gen]\n"+user+"\n", ""))
		if err == nil {
			_, _, err = s.Enforce()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %s", user, err, want)
		}
	}
}
