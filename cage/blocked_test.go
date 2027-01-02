package cage_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/door"
)

// TestBlocked: who was it that said no? Each of these was written by that program, in such a cage or without one.
func TestBlocked(t *testing.T) {
	dir := shop(t)
	d := shopTable(t, dir)
	script, tool := dir+"/src/build.sh", dir+"/deep/er/tool.env" // one is denied, and can be run but for that
	for _, path := range []string{script, tool} {
		must(t, os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700))
	}
	for name, tt := range map[string]struct {
		kind cage.Kind
		text string
		want string
	}{
		"cat":                       {cage.Agreed, "cat: config/secrets.yaml: Operation not permitted\n", "read config/secrets.yaml"},
		"go test, in its package":   {cage.Agreed, "--- FAIL: TestPay (0.00s)\n    pay_test.go:12: open ../config/secrets.yaml: operation not permitted\nFAIL\n", "read ../config/secrets.yaml"},
		"a program, in the folder":  {cage.Agreed, "open secrets.yaml: operation not permitted\n", "read secrets.yaml"},
		"python":                    {cage.Agreed, "PermissionError: [Errno 1] Operation not permitted: '" + dir + "/config/secrets.yaml'\n", "read " + dir + "/config/secrets.yaml"},
		"node":                      {cage.Agreed, "Error: EPERM: operation not permitted, open 'config/secrets.yaml'\n", "read config/secrets.yaml"},
		"zsh":                       {cage.Agreed, "zsh:1: operation not permitted: config/secrets.yaml\n", "read config/secrets.yaml"},
		"fits a pattern":            {cage.Agreed, "cat: deep/er/shop.env: Operation not permitted\n", "read deep/er/shop.env"},
		"fits one, in its folder":   {cage.Agreed, "open ./shop.env: operation not permitted\n", "read ./shop.env"},
		"a move":                    {cage.Agreed, "mv: rename config/secrets.yaml to src/a: Operation not permitted\n", "read config/secrets.yaml"},
		"a folder around it":        {cage.Agreed, "mv: rename config to src/c: Operation not permitted\n", "move " + dir + "/config"},
		"the same, by python":       {cage.Agreed, "PermissionError: [Errno 1] Operation not permitted: 'config' -> 'src/c'\n", "move " + dir + "/config"},
		"the same, it may write it": {cage.Whole, "rm: config: Operation not permitted\n", "move " + dir + "/config"},
		"the same, and it looks":    {cage.Look, "mv: rename config to src/c: Operation not permitted\n", "write config"},
		"a folder that may go":      {cage.Agreed, "mv: rename src to lib: Operation not permitted\n", ""},
		"not moved":                 {cage.Agreed, "chflags: config: Operation not permitted\n", ""},
		"twice":                     {cage.Agreed, strings.Repeat("cat: config/secrets.yaml: Operation not permitted\n", 3), "read config/secrets.yaml"},
		"it may":                    {cage.Agreed, "chflags: src/plain: Operation not permitted\n", ""},
		"it may, and only read":     {cage.Agreed, "sh: docs/prices.md: Operation not permitted\n", ""},
		"only read":                 {cage.Whole, "sh: docs/prices.md: Operation not permitted\n", "write docs/prices.md"},
		"it looks":                  {cage.Look, "touch: src/plain: Operation not permitted\n", "write src/plain"},
		"sh, by its path":           {cage.Look, "/bin/sh: src/plain: Operation not permitted\n", "write src/plain"},
		"bash, by its path":         {cage.Look, "/bin/bash: line 1: src/plain: Operation not permitted\n", "write src/plain"},
		"bash, and a key":           {cage.Agreed, "/bin/bash: line 1: config/secrets.yaml: Operation not permitted\n", "read config/secrets.yaml"},
		"a script":                  {cage.Look, script + ": line 3: src/plain: Operation not permitted\n", "write src/plain"},
		"a script, in zsh":          {cage.Look, script + ":3: operation not permitted: src/plain\n", "write src/plain"},
		"a script, from its folder": {cage.Look, "src/build.sh: line 3: src/plain: Operation not permitted\n", "write src/plain"},
		"a shell, of itself":        {cage.Look, "/bin/sh: fork: Operation not permitted\n", ""},
		"one that is denied":        {cage.Agreed, tool + ": Operation not permitted\n", "read " + tool},
		"it writes a program":       {cage.Look, "touch: " + script + ": Operation not permitted\n", "write " + script},
		"somebody else's":           {cage.Agreed, "rm: /etc/hosts: Permission denied\n", ""},
		"no such words":             {cage.Agreed, "config/secrets.yaml: no such key\n", ""},
		"ps":                        {cage.Agreed, "sh: /bin/ps: Operation not permitted\n", "start ps"},
		"ps, by a shell's path":     {cage.Agreed, "/bin/sh: /bin/ps: Operation not permitted\n", "start ps"},
		"ps, and nobody else":       {cage.Agreed, "/bin/ps: Operation not permitted\n", "start ps"},
		"ps, in zsh":                {cage.Agreed, "zsh:1: operation not permitted: ps\n", "start ps"},
		"a cage in a cage":          {cage.Agreed, "sandbox-exec: sandbox_apply: Operation not permitted\n", "inner"},
		"curl, and there is one":    {cage.Agreed, "curl: (6) Could not resolve host: pay.test\n", ""},
		"curl, and there is none":   {cage.Look, "curl: (6) Could not resolve host: pay.test\n", "network"},
		"go, and there is none":     {cage.Look, "dial tcp: lookup pay.test: no such host\n", "network"},
		"a server":                  {cage.Look, "listen tcp 127.0.0.1:0: bind: operation not permitted\n", "network"},
		"node, and there is none":   {cage.Look, "Error: getaddrinfo ENOTFOUND pay.test\n", "network"},
		"python, and there is none": {cage.Look, "socket.gaierror: [Errno 8] nodename nor servname provided, or not known\n", "network"},
	} {
		if strings.HasPrefix(name, "ps") && !setuidPs() {
			continue
		}
		// What ended well was not kept from anything, but for what is denied: cat KEY | head ends well.
		if b := cage.Of(d, tt.kind).Blocked(tt.text, dir, false, d); b.Any() != (strings.HasPrefix(tt.want, "read ") || strings.HasPrefix(tt.want, "start ")) {
			t.Errorf("%s, and it ended well: %+v", name, b)
		}
		b := cage.Of(d, tt.kind).Blocked(tt.text, dir, true, d)
		var got []string
		for _, f := range b.Files {
			got = append(got, fmt.Sprint(f.What, " ", f.Path))
			if f.What == access.Read && f.By.Line.Mode != access.Deny {
				t.Errorf("%s: by %+v", name, f.By)
			}
		}
		for _, path := range b.Moved {
			got = append(got, "move "+path)
		}
		for _, p := range b.Programs {
			got = append(got, "start "+p)
		}
		if b.Network {
			got = append(got, "network")
		}
		if b.Inner {
			got = append(got, "inner")
		}
		if s := strings.Join(got, ", "); s != tt.want || b.Any() != (s != "") {
			t.Errorf("%s: %q, want %q", name, s, tt.want)
		}
	}
	var none *cage.Plan
	if none.Blocked("cat: config/secrets.yaml: Operation not permitted", dir, true, d).Any() {
		t.Error("there is no cage")
	}
}

func setuidPs() bool {
	info, err := os.Stat("/bin/ps")
	return err == nil && info.Mode()&os.ModeSetuid != 0
}

// TestSaid: what the model reads of it, and what the user does. Each names the line that shut the file, or what kind of
// command it was.
func TestSaid(t *testing.T) {
	dir := shop(t)
	d := shopTable(t, dir)
	for name, tt := range map[string]struct {
		kind        cage.Kind
		text        string
		model, user string // in it; "": nothing is said
	}{
		"nothing":           {cage.Agreed, "ok\n", "", ""},
		"a key":             {cage.Agreed, "cat: config/secrets.yaml: Operation not permitted\n", `have ":workspace_roots/config/secrets.yaml = deny"`, `the sandbox kept "sh x" from reading ` + dir + "/config/secrets.yaml: :workspace_roots/config/secrets.yaml = deny (config.toml:9)"},
		"only read":         {cage.Whole, "sh: docs/prices.md: Operation not permitted\n", "docs", "from writing " + dir + "/docs/prices.md: :workspace_roots/docs = read"},
		"kept":              {cage.Whole, "touch: .git/x: Operation not permitted\n", ".git", "from writing " + dir + "/.git/x: :workspace_roots = write, but for .git"},
		"a folder around":   {cage.Agreed, "mv: rename config to src/c: Operation not permitted\n", dir + "/config is to stay where it is", "from moving, renaming or removing " + dir + "/config"},
		"it only looks":     {cage.Look, "touch: .git/x: Operation not permitted\n", "without anybody being asked", "only looks, which writes nothing"},
		"it looks at a key": {cage.Look, "cat: config/secrets.yaml: Operation not permitted\n", "Nobody can be asked", "config/secrets.yaml = deny (config.toml:9)"},
		"no network":        {cage.Look, "curl: (6) Could not resolve host: pay.test\n", "nothing reached over the network", "from the network"},
		"a cage in a cage":  {cage.Agreed, "sandbox_apply: Operation not permitted\n", "nobody make one inside another", "nobody make one inside another"},
	} {
		b := cage.Of(d, tt.kind).Blocked(tt.text, dir, true, d)
		model, user := b.Says(tt.kind), strings.Join(b.Tells(tt.kind, "sh x"), "\n")
		if (model == "") != (tt.model == "") || !strings.Contains(model, tt.model) || (user == "") != (tt.user == "") || !strings.Contains(user, tt.user) {
			t.Errorf("%s:\n%s\n%s", name, model, user)
		}
	}
	off, err := door.New(access.Profile{Files: []access.Line{{At: access.Root, Mode: access.Write}}, Offline: true}, door.Setting{Roots: []string{dir}})
	must(t, err)
	b := cage.Of(off, cage.Agreed).Blocked("curl: (6) Could not resolve host: pay.test\n", dir, true, off)
	if s := b.Says(cage.Agreed); !strings.Contains(s, "says nothing about the address") || len(b.Files) != 0 {
		t.Errorf("no network for good: %s", s)
	}
}

// TestNotes: what a plan does not hold is said in a sentence each, however much there is of it.
func TestNotes(t *testing.T) {
	where := func(sub string) access.Entry {
		return access.Entry{Line: access.Line{At: access.Workspace, Sub: sub, Mode: access.Deny}}
	}
	for name, tt := range map[string]struct {
		p    cage.Plan
		want []string // what each begins with
	}{
		"nothing": {cage.Plan{}, nil},
		"one":     {cage.Plan{Elsewhere: []string{"/a"}}, []string{"/a is denied and has another name"}},
		"many":    {cage.Plan{Elsewhere: []string{"/a", "/b", "/c", "/d", "/e"}, Short: true}, []string{"there are more files here", "/a, /b, /c and 2 more are denied and have other names"}},
		"doubles": {cage.Plan{Doubles: []string{"/shop/Docs"}}, []string{"/shop/Docs is called the same as another, or is in a folder that is, but for small and big letters"}},
		"rest": {cage.Plan{Unseen: []string{"/b\nb"}, Wider: []access.Entry{where("**/????")}, Alike: []cage.Alike{{In: "/shop", Names: []string{"packages", "", "config"}}, {In: "/shop", Names: []string{"x"}, All: true}}},
			[]string{"/b?b is denied and outside", ":workspace_roots/**/???? has more wildcards", "a pattern fits files in so many folders that the sandbox is not given each: no command can move or remove a folder that is called like one of /shop/packages/*/config, /shop/x/**"}},
	} {
		got := tt.p.Notes()
		if len(got) != len(tt.want) {
			t.Errorf("%s: %q", name, got)
			continue
		}
		for i := range got {
			if !strings.HasPrefix(got[i], tt.want[i]) {
				t.Errorf("%s: %q, want %q", name, got[i], tt.want[i])
			}
		}
	}
}
