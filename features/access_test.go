package features

import "testing"

// TestAccessProgramFeatures: the two flags of Lesson 37 are Codex's, with
// its stages and defaults: both stable, both on.
func TestAccessProgramFeatures(t *testing.T) {
	for _, key := range []string{CliDaybreak, APIKeyCyberAccessPrograms} {
		s, ok := All.Lookup(key)
		if !ok || s.Stage != Stable || !s.Default {
			t.Errorf("%s: %+v, %v", key, s, ok)
		}
		if !All.Resolve(nil).Enabled(key) || All.Resolve(map[string]bool{key: false}).Enabled(key) {
			t.Errorf("%s: not on by default, or not off when turned off", key)
		}
	}
}
