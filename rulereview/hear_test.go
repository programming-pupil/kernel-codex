package rulereview

import (
	"slices"
	"testing"
)

// TestHear: where a line has been, and whether it may have been anywhere else. A folder whose name nobody can read is none to
// look in.
func TestHear(t *testing.T) {
	for line, want := range map[string]struct {
		dirs []string
		lost bool
	}{
		"./check.sh":                              {[]string{"/w"}, false},
		"cd web && ./check.sh":                    {[]string{"/w", "/w/web"}, false},
		"cd web; cd ..; cd /v; ./check.sh":        {[]string{"/w", "/w/web", "/", "/v"}, false},
		"cd $APP && ./check.sh":                   {[]string{"/w"}, true},
		"cd web-$N && ./check.sh":                 {[]string{"/w"}, true},
		"cd we* && ./check.sh":                    {[]string{"/w"}, true},
		"cd ~ && ./check.sh":                      {[]string{"/w"}, true},
		"cd ~/shop && ./check.sh":                 {[]string{"/w"}, true},
		"cd - && ./check.sh":                      {[]string{"/w"}, true},
		"cd web api && ./check.sh":                {[]string{"/w"}, true},
		"cd \"$(git rev-parse x)\" && ./check.sh": {[]string{"/w"}, true},
		"popd; cd web; ./check.sh":                {[]string{"/w", "/w/web"}, true},
	} {
		all := hear(line, "/w")
		i := slices.IndexFunc(all, func(c command) bool { return slices.Equal(c.args, []string{"./check.sh"}) })
		if i < 0 {
			t.Fatalf("%s: %+v", line, all)
		}
		if c := all[i]; !slices.Equal(c.dirs, want.dirs) || c.lost != want.lost {
			t.Errorf("%s: %q, lost %v; want %q, %v", line, c.dirs, c.lost, want.dirs, want.lost)
		}
	}
}
