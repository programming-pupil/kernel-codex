package config

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// writer makes up what somebody writes in a config file.
type writer struct{ *rand.Rand }

func (w writer) one(of ...string) string { return of[w.IntN(len(of))] }

// lines are some lines of a profile, below the key of it.
func (w writer) lines(profile string) string {
	var fs, ws strings.Builder
	for _, at := range []string{":root", "~/notes", "TMP/out"} {
		if w.IntN(4) == 0 {
			fmt.Fprintf(&fs, "%q = %q\n", at, w.one("read", "write", "deny"))
		}
	}
	for _, at := range []string{".", "a", "a/b", "a/b/c.txt", "web", "web/a", ".git"} {
		if w.IntN(4) == 0 {
			fmt.Fprintf(&ws, "%q = %q\n", at, w.one("read", "write", "deny"))
		}
	}
	if w.IntN(5) == 0 {
		fmt.Fprintf(&ws, "%q = \"deny\"\n", w.one("**/*.env", "a/*/c.txt"))
	}
	return "[permissions." + profile + ".filesystem]\n" + fs.String() + "[permissions." + profile + ".filesystem.\":workspace_roots\"]\n" + ws.String()
}

// profiles are some profiles: of those called so, some are described, and may be built on one of on.
func (w writer) profiles(names, on []string) string {
	text := ""
	for i, name := range names {
		if w.IntN(3) == 0 {
			continue
		}
		if may := append(names[:i:i], on...); w.IntN(2) == 0 { // no circle: only on those before it
			text += fmt.Sprintf("[permissions.%s]\nextends = %q\n", name, w.one(may...))
		}
		text += w.lines(name)
	}
	return text
}

// project is the config of a folder of the project.
func (w writer) project() string {
	text := w.profiles([]string{"mine", "base", "shop"}, []string{":workspace", ":read-only"})
	if name := w.one("", "", "shop", "mine", ":workspace", ":danger-full-access"); name != "" {
		text = fmt.Sprintf("default_permissions = %q\n", name) + text
	}
	return text
}

var walks = flag.Uint64("walks", 240, "how many configs TestProfilesWalk makes up")

// TestProfilesWalk makes up what the user, two folders of a project and an admin write, and looks at what comes of
// it for some files. Whoever has a say besides the user gives nothing: with the project's configs no file may be
// touched that may not be without them, or with one of them alone; with the admin's requirements none that may not
// be without those, if the user said what they want. And an admin's line is kept to, whatever all the others write.
func TestProfilesWalk(t *testing.T) {
	over := map[access.Mode]int{access.Deny: 0, access.Read: 1, access.Write: 2}
	saw := map[string]int{}
	o, tmp := said(t, nil)
	o.Cwd = tmp + "/shop/web"
	ruleFiles(t, tmp, map[string]string{"shop/a/b/c.txt": "", "shop/web/a/b/c.txt": "", "out/x": "", "me/notes/n": ""})
	paths := []string{"x", "a/x", "a/b/c.txt", "a/b/new", ".env", ".git/config", "../x", "../a/x", "../a/b/c.txt", "../web/x", "../../out/x", "../../me/notes/n", "../../etc/x"}
	trust := "\n[projects." + quote(tmp+"/shop") + "]\ntrust_level = \"trusted\"\n"
	for seed := range *walks {
		w := writer{rand.New(rand.NewPCG(seed, 119))}
		own := []string{":workspace", ":read-only"}
		files := map[string]string{
			"home/config.toml":             w.profiles([]string{"base", "mine"}, own) + trust,
			"home/p.config.toml":           w.profiles([]string{"mine"}, own),
			"shop/.kcodex/config.toml":     w.project(),
			"shop/web/.kcodex/config.toml": w.project(),
			"etc/requirements.toml":        "",
		}
		if w.IntN(3) > 0 {
			files["home/config.toml"] = fmt.Sprintf("default_permissions = %q\n", w.one("mine", "base", ":workspace", ":read-only", ":danger-full-access")) + files["home/config.toml"]
		}
		if w.IntN(2) == 0 {
			files["etc/requirements.toml"] = "default_permissions = \"corp\"\n[allowed_permission_profiles]\ncorp = true\n" + w.one("", "\":read-only\" = true\n", "\":workspace\" = true\n") + "[permissions.corp]\nextends = \":workspace\"\n" + w.lines("corp")
		}
		deny := w.IntN(2) == 0
		if deny {
			files["etc/requirements.toml"] += "[permissions.filesystem]\ndeny_read = [\"TMP/shop/web/a\", \"TMP/**/*.env\"]\n"
		}
		at := o
		if w.IntN(4) == 0 {
			at.Profile = "p"
		}
		if w.IntN(4) == 0 {
			at.Overrides = Overrides{{Path: []string{"default_permissions"}, Value: w.one("mine", ":workspace", ":danger-full-access")}}
		}
		saved := w.one("", "", "", ":read-only", "mine")
		pick := func(without ...string) *door.Permissions {
			for name, text := range files {
				path := filepath.Join(tmp, name)
				for _, out := range without {
					if strings.HasPrefix(name, out) {
						text = ""
					}
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(strings.ReplaceAll(text, "TMP", tmp)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p, _, err := picked(at, saved)
			if err != nil {
				saw["wrong"]++
				return nil
			}
			return p
		}
		all := pick()
		if all == nil {
			continue
		}
		held := doorAt(t, all, tmp, "shop/web").Now() // none of the files it is asked about changes meanwhile
		less := func(who string, without *door.Permissions) {
			if without == nil {
				t.Fatalf("seed %d: without %s's it is wrong, and with it, it is not", seed, who)
			}
			free := doorAt(t, without, tmp, "shop/web").Now()
			for _, path := range paths {
				file := filepath.Join(tmp, "shop/web", path)
				got, base := lets(held, file), lets(free, file)
				if over[got] > over[base] {
					t.Fatalf("seed %d: %s: %s, and without %s's files %s\n%s", seed, path, got, who, base, files)
				}
				if got != base {
					saw[who+" takes"]++
				}
				saw[who]++
			}
		}
		less("the project", pick("shop/"))
		for who, files := range map[string]string{"one folder": "shop/web/", "the other folder": "shop/.kcodex/"} {
			if without := pick(files); without != nil { // what is left may have been built on what is gone
				less(who, without)
			}
		}
		if all.Name != "" {
			saw["in its place"]++
		}
		if asked := saved != "" || at.Overrides != nil || strings.HasPrefix(files["home/config.toml"], "default"); asked {
			less("the admin", pick("etc/"))
		}
		if deny {
			for _, path := range []string{"a/x", "a/b/c.txt", ".env", "../../out/.env"} {
				if got := lets(held, filepath.Join(tmp, "shop/web", path)); got != access.Deny {
					t.Fatalf("seed %d: %s: %s, and the admin lets nobody read it\n%s", seed, path, got, files)
				}
			}
		}
	}
	for what, n := range map[string]int{"the project": 1000, "the project takes": 150, "one folder takes": 60, "the other folder takes": 60, "the admin": 700, "the admin takes": 100, "in its place": 20} {
		if saw[what] < n {
			t.Errorf("%s: %d times, want %d", what, saw[what], n)
		}
	}
	t.Log(saw)
}
