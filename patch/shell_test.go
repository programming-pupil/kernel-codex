//go:build unix

package patch

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const body = "*** Begin Patch\n*** Add File: x\n+x\n*** End Patch\n"

func TestFromShell(t *testing.T) {
	heredoc := func(before, end string) string {
		return before + "<<" + end + "\n" + body + strings.Trim(end, `'" `) + "\n"
	}
	for _, tt := range []struct {
		line string
		dir  string
		ok   bool
	}{
		{heredoc("apply_patch ", "'EOF'"), "", true},
		{heredoc("apply_patch", " 'EOF' "), "", true},
		{heredoc("apply_patch ", `"PATCH"`), "", true},
		{heredoc("apply_patch ", "EOF"), "", true},
		{heredoc("applypatch ", "'EOF'"), "", true},
		{"\n  " + heredoc("apply_patch ", "'EOF'") + "\n \n", "", true},
		{strings.TrimSuffix(heredoc("apply_patch ", "'EOF'"), "\n"), "", true},
		{heredoc("cd sub/dir && apply_patch ", "'EOF'"), "sub/dir", true},
		{heredoc("cd ../a-b&&apply_patch ", "'EOF'"), "../a-b", true},
		{heredoc("cd 目录 && apply_patch ", "'EOF'"), "目录", true},
		{heredoc("cd 'a b$c' && apply_patch ", "'EOF'"), "a b$c", true},
		{heredoc(`cd "a b" && apply_patch `, "'EOF'"), "a b", true},

		// The shell does something else with these, or something more.
		{heredoc("cd ~/x && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd $D && apply_patch ", "'EOF'"), "", false},
		{heredoc(`cd "$D/x" && apply_patch `, "'EOF'"), "", false},
		{heredoc("cd \"`pwd`\" && apply_patch ", "'EOF'"), "", false},
		{heredoc(`cd a\ b && apply_patch `, "'EOF'"), "", false},
		{heredoc("cd s* && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd - && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd '-' && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd '' && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd a b && apply_patch ", "'EOF'"), "", false},
		{heredoc("cd a; apply_patch ", "'EOF'"), "", false},
		{heredoc("cd a || apply_patch ", "'EOF'"), "", false},
		{heredoc("cd a\napply_patch ", "'EOF'"), "", false},
		{heredoc("cd a && cd b && apply_patch ", "'EOF'"), "", false},
		{heredoc("echo x && apply_patch ", "'EOF'"), "", false},
		{heredoc("sudo apply_patch ", "'EOF'"), "", false},
		{heredoc("./apply_patch ", "'EOF'"), "", false},
		{heredoc("apply_patch --help ", "'EOF'"), "", false},
		{heredoc("X=1 apply_patch ", "'EOF'"), "", false},
		{heredoc("# apply_patch ", "'EOF'"), "", false},
		{heredoc("cat ", "'EOF'"), "", false},
		{heredoc("apply_patch ", "'EOF'") + "go test ./...\n", "", false},
		{heredoc("apply_patch ", "'EOF'") + "# done\n", "", false},
		{"apply_patch <<'EOF' && go test\n" + body + "EOF\n", "", false},
		{"apply_patch <<'EOF' | tee log\n" + body + "EOF\n", "", false},
		{"apply_patch <<'EOF' > log\n" + body + "EOF\n", "", false},
		{"(apply_patch <<'EOF'\n" + body + "EOF\n)", "", false},
		{"apply_patch <<-'EOF'\n" + body + "EOF\n", "", false},
		{"apply_patch <<\\EOF\n" + body + "EOF\n", "", false},
		{"apply_patch <<'EOF\"\n" + body + "EOF\n", "", false},
		{"apply_patch <<'EOF'\n" + body, "", false},
		{"apply_patch <<'EOF'\n" + body + "  EOF\n", "", false},
		{"apply_patch <<EOF\n" + strings.Replace(body, "+x", "+$HOME", 1) + "EOF\n", "", false},
		{"apply_patch <<EOF\n" + strings.Replace(body, "+x", "+`id`", 1) + "EOF\n", "", false},
		{"apply_patch <<EOF\n" + strings.Replace(body, "+x", `+a\\b`, 1) + "EOF\n", "", false},
		{"apply_patch '" + body + "'", "", false},
		{"apply_patch <<< '" + body + "'", "", false},
		{"apply_patch < x.patch", "", false},
		{"apply_patch", "", false},
		{"", "", false},
	} {
		text, dir, ok := FromShell(tt.line)
		if ok != tt.ok || dir != tt.dir || ok && text != body {
			t.Errorf("%s\n got %q, %q, %v; want %q, %v", tt.line, text, dir, ok, tt.dir, tt.ok)
		}
	}
	// What the shell would put in, in quotes stays as it is.
	raw := strings.Replace(body, "+x", "+$HOME `id` \\n", 1)
	if text, _, ok := FromShell("apply_patch <<'EOF'\n" + raw + "EOF"); !ok || text != raw {
		t.Errorf("got %q, %v", text, ok)
	}
}

// Whatever FromShell takes, the shells do the same with: give apply_patch
// this text, in this directory. Lines are put together at random from
// pieces that make good ones, and nearly good ones.
func TestFromShellAsShells(t *testing.T) {
	var shells []string
	for _, sh := range []string{"sh", "bash", "zsh"} {
		if path, err := exec.LookPath(sh); err == nil {
			shells = append(shells, path)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "work")
	for _, d := range []string{"bin", "work/sub/x", "work/a b", "work/a$D", "work/-P", "work/~", "work/目录", "home/x"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("sub/x", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	// An apply_patch that only says where it runs, and what it is given.
	for _, name := range []string{"apply_patch", "applypatch"} {
		if err := os.WriteFile(filepath.Join(root, "bin", name), []byte("#!/bin/sh\npwd -P\ncat\n"), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	pick := func(r *rand.Rand, of ...string) string { return of[r.IntN(len(of))] }
	taken := 0
	r := rand.New(rand.NewPCG(5, 7))
	for range 3000 {
		cd := ""
		if r.IntN(2) == 0 {
			cd = "cd " + pick(r, "sub", "./sub/x", "link/..", "'a b'", `"a b"`, "'a$D'", `"a$D"`, "a$D", "~", "'~'", "-", "-P", "'-P'", `a\ b`, "s*", "目录", dir+"/sub", "+1") +
				pick(r, " && ", "&&", " && ", "; ")
		}
		end := pick(r, "EOF", "EOF", "END_1")
		quoted := pick(r, end, "'"+end+"'", "'"+end+"'", `"`+end+`"`, `\`+end)
		text := ""
		for range r.IntN(4) {
			text += pick(r, "+x", " EOF", "EOF ", "+$HOME", "+`echo`", `+a\\b`, "", "+中文", "\t+tab", "+'") + "\n"
		}
		line := cd + pick(r, "apply_patch", "applypatch", "apply_patch") + pick(r, " ", "", "  ") + pick(r, "<<", "<<", "<<", "<<-") + pick(r, "", " ") +
			quoted + pick(r, "", "", " ") + "\n" + text + end + pick(r, "\n", "", "\n\n", " \n", "\ntrue\n")
		got, to, ok := FromShell(line)
		if !ok {
			continue
		}
		if taken++; taken > 60 {
			break // enough: each starts three shells
		}
		at := filepath.Join(dir, to)
		if filepath.IsAbs(to) {
			at = to
		}
		if at, err = filepath.EvalSymlinks(at); err != nil {
			t.Fatalf("%s\nthere is no %s", line, to)
		}
		for _, sh := range shells {
			cmd := exec.Command(sh, "-c", line)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + filepath.Join(root, "bin") + ":/usr/bin:/bin", "HOME=" + filepath.Join(root, "home"), "D=sub", "LC_ALL=C.UTF-8"}
			out, err := cmd.CombinedOutput()
			if want := fmt.Sprintf("%s\n%s", at, got); err != nil || string(out) != want {
				t.Errorf("%s: %s\n%s\n got %q, %v\nwant %q", sh, line, strings.Repeat("-", 20), out, err, want)
			}
		}
	}
	if taken < 60 {
		t.Errorf("only %d lines were taken", taken)
	}
}

func TestBare(t *testing.T) {
	for line, want := range map[string]bool{
		body:                              true,
		"\n " + body:                      true,
		"*** Begin Patch\nnot a good one": true,
		"apply_patch <<'EOF'\n" + body:    false,
		"echo '*** Begin Patch'":          false,
		"cat x\n*** Begin Patch\n":        false,
	} {
		if got := Bare(line); got != want {
			t.Errorf("Bare(%q) = %v", line, got)
		}
	}
}
