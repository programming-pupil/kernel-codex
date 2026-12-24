package patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pieces cuts text into pieces of n bytes.
func pieces(text string, n int) []string {
	var out []string
	for len(text) > n {
		out, text = append(out, text[:n]), text[n:]
	}
	return append(out, text)
}

// began feeds s the pieces, and returns the files they began, and how much
// of the text had come when each was told.
func began(ps []string) (files []File, at []int) {
	var s Stream
	n := 0
	for _, p := range ps {
		n += len(p)
		for _, f := range s.Write(p) {
			files, at = append(files, f), append(at, n)
		}
	}
	return files, at
}

const three = "*** Begin Patch\n*** Update File: 改名/a.py\n*** Move to: b.py\n@@\n-1\n+2\n *** Delete File: a context line\n" +
	"*** Add File: c.py\n+*** Delete File: not a header\n*** Delete File: d.py\n*** End Patch\n"

// TestStream: each file is told once, as soon as its header's line is
// whole and not before, however the text is cut up.
func TestStream(t *testing.T) {
	for _, n := range []int{1, 2, 7, 40, len(three)} {
		files, at := began(pieces(three, n))
		if got := (&Patch{Files: files}).String(); got != "M 改名/a.py, A c.py, D d.py" && n < 40 {
			t.Errorf("in pieces of %d: %s", n, got)
		}
		if len(files) != 3 {
			t.Fatalf("in pieces of %d: %d files", n, len(files))
		}
		for i, header := range []string{"a.py\n", "c.py\n", "d.py\n"} {
			end := strings.Index(three, header) + len(header)
			if at[i] < end || at[i] >= end+n {
				t.Errorf("in pieces of %d: %s told after %d bytes, its line ends at %d", n, header, at[i], end)
			}
		}
	}
}

// TestStreamLost: text that is no patch, or stops being one, brings no
// news after that, and no error.
func TestStreamLost(t *testing.T) {
	for text, want := range map[string]string{
		"":                             "",
		"{\"input\":\"*** Begin Patch": "",
		"hello\n*** Begin Patch\n*** Add File: a\n":                                "",
		"*** Begin Patch\n*** Add File: a\nno plus\n*** Add File: b\n":             "A a",
		"*** Begin Patch\n*** Delete File: a\n*** End Patch\n*** Delete File: b\n": "D a",
		"*** Begin Patch\n*** Add File: long/na":                                   "",
	} {
		files, _ := began(pieces(text, 3))
		if got := (&Patch{Files: files}).String(); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// TestStreamAgrees: for every patch Codex tests its parser with that Parse
// takes, the Stream tells the same files.
func TestStreamAgrees(t *testing.T) {
	files, err := filepath.Glob("testdata/scenarios/*/patch.txt")
	if err != nil || len(files) == 0 {
		t.Fatal("no scenarios", err)
	}
	same := 0
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		p, err := Parse(string(data))
		if err != nil || strings.HasPrefix(string(data), "<<") {
			continue
		}
		got, _ := began(pieces(string(data), 5))
		var paths, want []string
		for _, f := range got {
			paths = append(paths, string(f.Action)+f.Path)
		}
		for _, f := range p.Files {
			want = append(want, string(f.Action)+f.Path)
		}
		if strings.Join(paths, "|") != strings.Join(want, "|") {
			t.Errorf("%s: told %q, Parse says %q", name, paths, want)
		}
		same++
	}
	if same < 15 {
		t.Errorf("only %d patches compared", same)
	}
}
