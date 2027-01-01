package readonly

import (
	"slices"
	"strings"
	"testing"
)

// TestDefault: the list is one, no line is written twice, and none of what would run a
// program or write a file is on it.
func TestDefault(t *testing.T) {
	l, err := Parse(Default)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(Default) {
		if name := strings.TrimSpace(strings.Split(line, "|")[0]); name != "" {
			n++
		}
	}
	if n != len(l.programs) {
		t.Errorf("%d lines for %d programs: one is there twice", n, len(l.programs))
	}
	for name, not := range map[string]string{
		"sort": "-o --output -T --compress-program --files0-from", "find": "-exec -execdir -ok -okdir -delete -fprint -fprintf -fprint0 -fls -L -follow -files0-from -f",
		"rg": "--pre --pre-glob -z --search-zip --hostname-bin -L --follow --hidden -. -u --unrestricted --no-ignore -f --file --ignore-file --type-add", "rg --files": "--pre -z -L --follow -e --regexp -c --count --count-matches -l --files-with-matches --files-without-match --json --type-list -u -f --file",
		"sed": "-i -f -I --in-place --file -s", "uniq": "-o", "grep": "-r -R -f -z -Z --recursive", "tail": "-f -F --follow", "file": "-C -f -m -z -Z", "diff": "-l -r --paginate",
		"date": "-s -f -j --set", "ls": "-D -I -L -T -w", "stat": "-f", "df": "-T -t", "nl": "", "tr": "", "cut": "", "du": "-L -H -X --files0-from", "wc": "--files0-from",
	} {
		p := l.programs[name]
		if p == nil {
			t.Errorf("%s is not on the list", name)
			continue
		}
		for _, o := range strings.Fields(not) {
			if _, ok := p.options[o]; ok {
				t.Errorf("%s has %s", name, o)
			}
		}
	}
	for _, name := range strings.Fields("env printenv xargs tee awk gawk git python python3 perl ruby node sh bash zsh eval exec source . command builtin sudo nohup nice time timeout watch ssh curl wget jq less more man vi vim ps top kill make go npm test [ export unset set read history fc alias xxd tree dd install cp mv rm ln touch mkdir arch hostname") {
		if l.programs[name] != nil {
			t.Errorf("%s is on the list", name)
		}
	}
}

func TestParse(t *testing.T) {
	for table, want := range map[string]string{
		"x": "want: program", "x | | | | |": "want: program", " | -a | ": "the name of a program", "a/b | |": "the name of a program", "x | a |": `"a" is no option`, "x | - |": `"-" is no option`,
		"x | -a=what |": "none of what there is", "x | | what": "cannot follow", "x | | text… file": "cannot follow", "x | -a | text | -b": "none of its options",
	} {
		if _, err := Parse(table); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, not %s", table, err, want)
		}
	}
}

// TestNames: what the model is told of the list is what it has to write.
func TestNames(t *testing.T) {
	names := Known.Names()
	for _, want := range []string{"cat", "sed -n", "command -v", "rg", "find"} {
		if !slices.Contains(names, want) {
			t.Errorf("no %q in %q", want, names)
		}
	}
	for _, name := range names {
		if slices.Contains([]string{"sed", "rg --files", "git", "env"}, name) || strings.Contains(name, "|") {
			t.Errorf("%q is in %q", name, names)
		}
	}
	if n := (*List)(nil).Names(); n != nil {
		t.Errorf("no list has %q", n)
	}
}
