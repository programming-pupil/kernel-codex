package shellenv

import (
	"os/exec"
	"testing"
)

// TestPathFirst: the directory goes in front of whatever PATH the policy
// leaves, once, and makes no PATH where there is none. Lesson 55.
func TestPathFirst(t *testing.T) {
	const first = "/kcodex/bin"
	for _, tt := range []struct {
		name   string
		policy Policy
		base   []string
		want   string
	}{
		{"inherited", Policy{}, []string{"PATH=/usr/bin:/bin"}, first + ":/usr/bin:/bin"},
		{"set by the policy", Policy{Set: map[string]string{"PATH": "/only"}}, []string{"PATH=/usr/bin"}, first + ":/only"},
		{"empty", Policy{}, []string{"PATH="}, first},
		{"none", Policy{Inherit: None}, []string{"PATH=/usr/bin"}, "-"},
		{"in there already", Policy{}, []string{"PATH=/opt/bin:" + first + ":/bin"}, "/opt/bin:" + first + ":/bin"},
	} {
		cmd := &exec.Cmd{}
		Env{Policy: tt.policy, Base: tt.base, PathFirst: first}.Set(cmd, Command{})
		if got := value(cmd.Env, "PATH"); got != tt.want {
			t.Errorf("%s: PATH=%s, want %s", tt.name, got, tt.want)
		}
	}
}
