package usershell

import (
	"errors"
	"slices"
	"testing"
)

func TestForCall(t *testing.T) {
	yes, no := true, false
	bash, sh := Shell{Bash, "/home/me/bin/bash"}, Shell{Sh, "/bin/sh"}
	for _, tt := range []struct {
		what  string
		c     Commands
		name  string
		login *bool
		want  Shell
		wantL bool
		err   error
	}{
		{"no shell known", Commands{}, "", nil, Shell{}, false, nil},
		{"no shell known, login", Commands{}, "", &yes, Shell{}, true, nil},
		{"nothing said", Commands{User: bash}, "", nil, bash, true, nil},
		{"no login", Commands{User: bash}, "", &no, bash, false, nil},
		{"another shell", Commands{User: bash}, "sh", nil, sh, true, nil},
		{"off, nothing said", Commands{User: bash, NoLogin: true}, "", nil, bash, false, nil},
		{"off, no login", Commands{User: bash, NoLogin: true}, "", &no, bash, false, nil},
		{"off, login", Commands{User: bash, NoLogin: true}, "", &yes, Shell{}, false, ErrNoLogin},
	} {
		got, login, err := tt.c.ForCall(tt.name, tt.login)
		if got != tt.want || login != tt.wantL || !errors.Is(err, tt.err) {
			t.Errorf("%s: %+v, %v, %v", tt.what, got, login, err)
		}
	}
	if got := (Commands{User: bash, NoLogin: true}).ForUser("ls", ""); !slices.Equal(got, []string{bash.Path, "-lc", "ls"}) {
		t.Errorf("the user's: %q", got)
	}
	if got := (Commands{}).ForUser("ls", ""); !slices.Equal(got, []string{"/bin/sh", "-c", "ls"}) {
		t.Errorf("the user's, no shell known: %q", got)
	}
}
