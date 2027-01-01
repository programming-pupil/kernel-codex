package remember

import (
	"strings"
	"testing"
)

// Lesson 117: which file of the project's a command runs, where the table knows; and nowhere else.
func TestFile(t *testing.T) {
	for line, want := range map[string]string{
		"sh tools/check.sh":                  "tools/check.sh",
		"sh tools/check.sh all":              "tools/check.sh",
		"python3 -u manage.py test":          "manage.py",
		"node scripts/build.js":              "scripts/build.js",
		"./gradlew test":                     "./gradlew",
		"./tools/check.sh --all":             "./tools/check.sh",
		"tools/check.sh":                     "tools/check.sh",
		"make test":                          "", // the Makefile is not looked into
		"npm run build":                      "",
		"python3 -m pytest tests":            "",
		"go test ./...":                      "",
		"mkdir -p a/b":                       "",
		"sh":                                 "",
		"bash -c ls":                         "",
		"":                                   "",
		"go run ./cmd/x":                     "", // a package: what of it is a file, nobody asked
		"prettier --write web/a.ts":          "",
		"git add remember/file.go":           "",
		"curl https://shop.test/install.sh":  "",
		"env sh tools/check.sh":              "",
		"npx prettier --check src/cart.test": "",
	} {
		if got := Known.File(strings.Fields(line)); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
	if (*Table)(nil).File([]string{"sh", "x.sh"}) != "" || (*Table)(nil).Knows("npm") {
		t.Error("no table knows something")
	}
	for program, want := range map[string]bool{"npm": true, "/usr/bin/git": true, "gh": true, "jq": false, "rm": false, "tools/check.sh": false, "<file>": false, "": false} {
		if got := Known.Knows(program); got != want {
			t.Errorf("knows %q: %v", program, got)
		}
	}
	if _, why := Known.Cut(strings.Fields("npm publish --tag next")); why == "" {
		t.Error("npm publish has a line")
	} else if what, ok := Unlisted(why); !ok || what != "npm publish" {
		t.Errorf("%q: %q, %v", why, what, ok)
	}
	if what, ok := Unlisted("it runs outside of where you work"); ok {
		t.Errorf("%q is not on the list", what)
	}
}
