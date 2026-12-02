package features

import (
	"regexp"
	"strings"
	"testing"
)

// test is a registry with a feature at each stage.
var test = Registry{
	{Key: "dev", Stage: UnderDevelopment},
	{Key: "dev_on", Stage: UnderDevelopment, Default: true},
	{Key: "try", Stage: Experimental},
	{Key: "done", Stage: Stable, Default: true},
	{Key: "old", Stage: Deprecated, Default: true, Instead: "Use [features].done instead."},
	{Key: "gone", Stage: Removed},
}

// TestResolve: each feature at its default, unless the table says; a
// removed one stays as it is; a key that is not a feature is no feature.
func TestResolve(t *testing.T) {
	set := test.Resolve(map[string]bool{"dev": true, "done": false, "gone": true, "nope": true})
	want := Set{"dev": true, "dev_on": true, "try": false, "done": false, "old": true, "gone": false}
	if len(set) != len(want) {
		t.Errorf("Resolve = %v, want %v", set, want)
	}
	for k, on := range want {
		if set.Enabled(k) != on {
			t.Errorf("%s: %t, want %t", k, set.Enabled(k), on)
		}
	}
	if set.Enabled("nope") {
		t.Error("a key that is not a feature is on")
	}
}

// TestNotices: a deprecated feature set says what to use instead; features
// under development say so when the table turns them on, not when they are
// on by default, nor when turned off; quiet keeps that one still.
func TestNotices(t *testing.T) {
	for _, tt := range []struct {
		name  string
		table map[string]bool
		quiet bool
		want  []string
	}{
		{"nothing set", nil, false, nil},
		{"on by default", map[string]bool{"done": true}, false, nil},
		{"turned off", map[string]bool{"dev_on": false}, false, nil},
		{"turned on", map[string]bool{"dev_on": true, "dev": true}, false,
			[]string{"under-development features enabled: dev, dev_on. They are incomplete and may behave unpredictably. To stop this warning, set suppress_unstable_features_warning = true in your config.toml."}},
		{"quiet", map[string]bool{"dev": true}, true, nil},
		{"deprecated", map[string]bool{"old": false, "gone": true, "nope": true}, true,
			[]string{"[features].old is deprecated. Use [features].done instead."}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := test.Notices(tt.table, tt.quiet)
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("Notices =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// TestAll: kcodex's features have keys that can be written bare in TOML,
// each once, and a line that says what they do.
func TestAll(t *testing.T) {
	bare := regexp.MustCompile(`^[a-z0-9_]+$`)
	seen := map[string]bool{}
	for _, s := range All {
		if !bare.MatchString(s.Key) || seen[s.Key] || s.Doc == "" {
			t.Errorf("feature %+v", s)
		}
		seen[s.Key] = true
		if got, ok := All.Lookup(s.Key); !ok || got.Key != s.Key {
			t.Errorf("Lookup(%s) = %+v, %t", s.Key, got, ok)
		}
	}
	if _, ok := All.Lookup("fast_mode"); ok {
		t.Error("Lookup found a feature kcodex does not have")
	}
}
