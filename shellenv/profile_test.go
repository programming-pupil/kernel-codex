package shellenv

import "testing"

// TestPermissionProfile: a command knows by which permissions it runs, whatever the user's policy sets or leaves out;
// and one that runs by none does not take what an outer kcodex ran by for its own. Lesson 119.
func TestPermissionProfile(t *testing.T) {
	base := []string{"PATH=/bin", PermissionProfile + "=outer"}
	for _, tt := range []struct {
		name, now, want string
		policy          Policy
	}{
		{"", "shop", "shop", Policy{}},
		{"set", "shop", "shop", Policy{Set: map[string]string{PermissionProfile: "forged"}}},
		{"left out", "shop", "shop", Policy{Inherit: None, IncludeOnly: []string{"PATH"}}},
		{"none", "", "-", Policy{}},
		{"none, and set", "", "-", Policy{Set: map[string]string{PermissionProfile: "forged"}}},
	} {
		if got := value(tt.policy.Build(base, Command{PermissionProfile: tt.now}), PermissionProfile); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
