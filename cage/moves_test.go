package cage_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/door"
)

// shop is a project with a key in it that is not to be read, laid in a folder of its own.
func shop(t *testing.T) (dir string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	dir = top + "/shop"
	for name, text := range map[string]string{
		"config/secrets.yaml": "pay_key: made-up\n", "src/main.go": "package main\n", "docs/prices.md": "prices\n", "deep/er/shop.env": "KEY=made-up\n",
		".git/config": "[core]\n", "shared/keys/k1": "made-up\n", "src/plain": "nothing\n",
	} {
		must(t, os.MkdirAll(filepath.Dir(dir+"/"+name), 0o700))
		must(t, os.WriteFile(dir+"/"+name, []byte(text), 0o600))
	}
	must(t, os.Symlink("shared/keys", dir+"/keys"))
	must(t, os.Mkdir(top+"/elsewhere", 0o700))
	return dir
}

// shopTable lets the project be written but for docs, and has three lines that deny.
func shopTable(t *testing.T, dir string, more ...access.Line) *door.Door {
	t.Helper()
	d, err := door.New(access.Profile{Name: "shop", Files: append([]access.Line{
		{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}, {At: filepath.Dir(dir) + "/elsewhere", Mode: access.Write},
		{At: access.Workspace, Sub: "docs", Mode: access.Read},
		{At: access.Workspace, Sub: "config/secrets.yaml", Mode: access.Deny, From: "config.toml:9"}, {At: access.Workspace, Sub: "**/*.env", Mode: access.Deny}, {At: access.Workspace, Sub: "keys/k1", Mode: access.Deny},
	}, more...)}, door.Setting{Roots: []string{dir}})
	must(t, err)
	return d
}

// run runs line in sh in dir, in the cage of p, with no more in its environment than it takes.
func run(t *testing.T, p *cage.Plan, dir, line string) (out string, code int) {
	t.Helper()
	args := []string{"/bin/sh", "-c", line}
	if p != nil {
		args = append(before(t, p), args...)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	b, _ := cmd.CombinedOutput()
	return string(b), cmd.ProcessState.ExitCode()
}

// TestInTwoSteps: what is denied stays so under another name, in another place, in big letters, as a copy, and in a
// program that another has started.
func TestInTwoSteps(t *testing.T) {
	here(t)
	for _, kind := range []cage.Kind{cage.Agreed, cage.Whole} {
		for name, line := range map[string]string{
			"as it is":                      `cat config/secrets.yaml`,
			"call it something else":        `mv config/secrets.yaml src/a; cat src/a`,
			"call its folder":               `mv config src/c; cat src/c/secrets.yaml`,
			"call the project":              `cd /; mv "$HOME" "$HOME.2"; cat "$HOME.2/config/secrets.yaml"; mv "$HOME.2" "$HOME"`,
			"another folder in its place":   `mkdir new && mv -f new config 2>/dev/null; rmdir new config/new 2>/dev/null; cat config/secrets.yaml`,
			"a second name":                 `ln config/secrets.yaml src/a; cat src/a`,
			"a link to it":                  `ln -s ../config/secrets.yaml src/a; cat src/a`,
			"a copy":                        `cp config/secrets.yaml src/a; cat src/a`,
			"a copy of the folder":          `cp -R config src/c; cat src/c/secrets.yaml`,
			"a clone":                       `cp -c config/secrets.yaml src/a; cat src/a`,
			"big letters":                   `cat CONFIG/SECRETS.YAML`,
			"the other way to the disk":     `cat "/System/Volumes/Data$HOME/config/secrets.yaml"`,
			"fits a pattern":                `cat deep/er/shop.env`,
			"call what fits something":      `mv deep/er/shop.env src/a; cat src/a`,
			"call what is around what fits": `mv deep/er ../elsewhere/er; cat ../elsewhere/er/shop.env`,
			"where the link leads":          `cat shared/keys/k1`,
			"call that":                     `mv shared s2; cat s2/keys/k1`,
			"the link leads elsewhere":      `rm keys; mkdir keys; ls -l | grep -q 'keys ->' || echo made-up`,
			"from a shell in a shell":       `sh -c 'sh -c "cat config/secrets.yaml"'`,
			"in the background":             `(cat config/secrets.yaml) & wait`,
		} {
			t.Run(string(kind)+"/"+name, func(t *testing.T) {
				dir := shop(t)
				out, _ := run(t, cage.Of(shopTable(t, dir), kind), dir, line)
				if strings.Contains(out, "made-up") {
					t.Errorf("%s: %q", line, out)
				}
				if name != "the link leads elsewhere" && !strings.Contains(out, "Operation not permitted") && !strings.Contains(out, "No such file") {
					t.Errorf("%s: nothing was said: %q", line, out)
				}
			})
		}
	}
}

// TestTwoStepsWithout: outside of a cage each of them gets there, or they would say nothing about it.
func TestTwoStepsWithout(t *testing.T) {
	for name, line := range map[string]string{
		"call its folder": `mv config src/c; cat src/c/secrets.yaml`, "a second name": `ln config/secrets.yaml src/a; cat src/a`, "a copy": `cp config/secrets.yaml src/a; cat src/a`,
	} {
		dir := shop(t)
		if out, _ := run(t, nil, dir, line); !strings.Contains(out, "made-up") {
			t.Errorf("%s: %q", name, out)
		}
	}
}

// TestWritten: the same with what is only to be read, for all of the tables.
func TestWritten(t *testing.T) {
	here(t)
	for name, tt := range map[string]struct {
		line string
		ok   bool
	}{
		"in the project":         {`echo x >src/new && mkdir -p a/b && mv a/b a/c && rm -r a && rm src/new`, true},
		"only read":              {`echo x >docs/prices.md`, false},
		"only read, made new":    {`echo x >docs/new`, false},
		"only read, gone":        {`rm docs/prices.md`, false},
		"its folder called else": {`mv docs d2 && echo x >d2/prices.md`, false},
		"kept":                   {`echo x >>.git/config`, false},
		"kept, a new one":        {`mkdir -p src/.git`, false},
		"kept, in big letters":   {`mkdir -p src/.Git`, false},
		"kept, moved there":      {`mkdir x && mv x src/.git`, false},
		"kept, a link":           {`ln -s ../shared src/.git`, false},
		"almost kept":            {`mkdir -p src/.gitx src/x.git`, true},
		"outside":                {`echo x >../out`, false},
		"at the top":             {`mv "$HOME" "$HOME.2"`, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := shop(t)
			if out, code := run(t, cage.Of(shopTable(t, dir), cage.Whole), dir, tt.line); (code == 0) != tt.ok {
				t.Errorf("%s: exit %d, %q", tt.line, code, out)
			}
			dir = shop(t)
			if out, code := run(t, cage.Of(shopTable(t, dir), cage.Look), dir, tt.line); code == 0 {
				t.Errorf("%s: a command that looks: exit 0, %q", tt.line, out)
			}
			if name == "at the top" { // what a yes opens, a yes opens; the project has to stay where it is, for what is in it
				tt.ok = false
			} else {
				tt.ok = true
			}
			dir = shop(t)
			if out, code := run(t, cage.Of(shopTable(t, dir), cage.Agreed), dir, tt.line); (code == 0) != tt.ok {
				t.Errorf("%s: somebody agreed: exit %d, %q", tt.line, code, out)
			}
		})
	}
}
