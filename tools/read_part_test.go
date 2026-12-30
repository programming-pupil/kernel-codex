package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
)

// reader reads files of a folder of its own, for a model that keeps 2,000 tokens
// of an output.
type reader struct {
	t    *testing.T
	dir  string
	tool readFile
	turn Turn
}

func newReader(t *testing.T, files map[string]string) *reader {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", []string{"parent"}, spill.Limits{})
	return &reader{t, dir, readFile{root}, Turn{Truncation: excerpt.InTokens(2000), Outputs: folder, Reader: spill.ByReadFile}}
}

// read is what read_file gives for args, an error as the model reads it; it
// always fits.
func (r *reader) read(ctx context.Context, args map[string]any) codexapi.Result {
	r.t.Helper()
	b, _ := json.Marshal(args)
	res, err := r.tool.HandleParts(ctx, Call{Turn: r.turn, Arguments: string(b)})
	if err != nil {
		return codexapi.Result{Text: "error: " + err.Error()}
	}
	if !forScript(ctx) && !excerpt.Fits(res.Text, excerpt.Gate(r.turn.Truncation)) {
		r.t.Errorf("%v: %d tokens", args, excerpt.Tokens(res.Text))
	}
	return res
}

type m = map[string]any

func TestReadFileInParts(t *testing.T) {
	r := newReader(t, map[string]string{
		"short":  "one\ntwo FAIL\nthree\nfour Fail\nfive", // no line end at the end
		"empty":  "",
		"long":   rowsOf(1440),
		"one":    `{"orders":[` + strings.Repeat(`{"id":"ORD-1","ok":true},`, 60_000) + `{"id":"ORD-48213","ok":false}]}`,
		"中文":     strings.Repeat("第一行很长，没有空格也没有标点，全是汉字🙂", 5000) + "\n短\n",
		"binary": "a\n" + strings.Repeat("\xff\xfe", 20_000) + "\nb\n",
	})
	for _, tt := range []struct {
		args       m
		start, end string // of what it gives; the same twice: all of it
	}{
		{m{"path": "short"}, "one\ntwo FAIL\nthree\nfour Fail\nfive", ""},
		{m{"path": "empty"}, "", ""},
		{m{"path": "short", "offset": 2, "limit": 2}, "two FAIL\nthree\n\n(Lines 2 to 3 of 5. Go on with offset 4.)", ""},
		{m{"path": "short", "offset": 4}, "four Fail\nfive\n\n(Lines 4 to 5 of 5.)", ""},
		{m{"path": "short", "offset": 5, "limit": 100}, "five\n\n(Line 5 of 5.)", ""},
		{m{"path": "short", "offset": 6}, "error: there is no line 6: the last one is 5", ""},
		{m{"path": "short", "offset": 0}, "error: offset is the number of a line, and the first one is 1", ""},
		{m{"path": "short", "limit": 0}, "error: limit is how many lines you want, 1 at least", ""},
		{m{"path": "empty", "offset": 1}, "\n(The file is empty.)", ""},
		{m{"path": "short", "find": "FAIL"}, "2: two FAIL\n\n(1 line has it.)", ""},
		{m{"path": "short", "find": "e"}, "1: one\n3: three\n5: five\n\n(3 lines have it.)", ""},
		{m{"path": "short", "find": "e", "limit": 1}, "1: one\n\n(3 lines have it, and these are the first 1. Go on with offset 3.)", ""},
		{m{"path": "short", "find": "e", "offset": 4}, "5: five\n\n(1 line has it.)", ""},
		{m{"path": "short", "find": "fail"}, "\n(No line has it as it is written here. 2 have it with other small and capital letters, line 2 the first.)", ""},
		{m{"path": "short", "find": "six"}, "\n(No line has it.)", ""},
		{m{"path": "short", "find": "one", "offset": 2}, "\n(No line has it, from line 2 on.)", ""},
		{m{"path": "short", "find": "one\ntwo"}, "error: find is a piece of one line: there can be no line end in it", ""},
		{m{"path": "../x"}, "error: openat ../x: path escapes from parent", ""},
		{m{"path": "long"}, "Warning: truncated output (original token count: ", "\ncase 01440 ok 0.25s\n\nThe file has all of it: read_file searches it (find), or reads a part of it (offset, limit)."},
		{m{"path": "long", "find": "case 0121"}, "1210: case 01210 ok 0.25s\n1211: ", "\n1219: case 01219 ok 0.25s\n\n(10 lines have it.)"},
		{m{"path": "one"}, "Warning: truncated output (original token count: ", "The file has all of it: read_file searches it (find), or reads a part of it (offset, limit)."},
		{m{"path": "one", "offset": 1}, `{"orders":[{"id":"ORD-1",`, "\n\n(Line 1 of 1. That is only the start of line 1, which has 1500042 bytes: find gives you what is around a word in it.)"},
		{m{"path": "one", "find": "ORD-48213"}, `1: …ORD-1","ok":true},{"id":"ORD-1","ok":true},`, `,{"id":"ORD-48213","ok":false}]}` + "\n\n(1 line has it.)"},
		{m{"path": "one", "find": "ORD-1"}, `1: {"orders":[{"id":"ORD-1",`, " times more in this line)\n\n(1 line has it.)"},
		{m{"path": "中文", "offset": 1}, "第一行很长，", "Go on with offset 2.)"},
		{m{"path": "中文", "offset": 2}, "短\n\n(Line 2 of 2.)", ""},
		{m{"path": "中文", "find": "🙂"}, "1: 第一行很长，", " times more in this line)\n\n(1 line has it.)"},
		{m{"path": "binary", "offset": 2, "limit": 1}, "\uFFFD\n\n(Line 2 of 3. Go on with offset 3.)", ""},
		{m{"path": "binary", "find": "b"}, "3: b\n\n(1 line has it.)", ""},
	} {
		got := r.read(t.Context(), tt.args).Text
		if !strings.HasPrefix(got, tt.start) || !strings.HasSuffix(got, tt.end) || tt.end == "" && got != tt.start || strings.Contains(tt.start, "中") && strings.Contains(got, "\uFFFD") {
			t.Errorf("%v: %.200q … %q", tt.args, got, got[max(0, len(got)-200):])
		}
	}
}

func rowsOf(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "case %05d ok 0.25s\n", i+1)
	}
	return b.String()
}

// TestReadFileGoesOn: whoever does what the last line says comes to the end, and
// has read everything, once.
func TestReadFileGoesOn(t *testing.T) {
	for _, word := range []string{"", "ok"} {
		r := newReader(t, map[string]string{"long": rowsOf(1440)})
		args := m{"path": "long", "offset": 1}
		if word != "" {
			args["find"] = word
		}
		var all strings.Builder
		for times := 0; ; times++ {
			body, says, ok := strings.Cut(r.read(t.Context(), args).Text, "\n\n(")
			if !ok || times > 20 {
				t.Fatalf("find %q: %d times: %.200q", word, times, body)
			}
			all.WriteString(body + "\n")
			_, next, more := strings.Cut(says, "Go on with offset ")
			if !more {
				break
			}
			var n int
			if _, err := fmt.Sscanf(next, "%d.", &n); err != nil {
				t.Fatal(err)
			}
			args["offset"] = n
		}
		want := rowsOf(1440)
		if word != "" {
			var b strings.Builder
			for i, line := range strings.SplitAfter(strings.TrimSuffix(want, "\n"), "\n") {
				fmt.Fprintf(&b, "%d: %s", i+1, line)
			}
			want = b.String() + "\n"
		}
		if all.String() != want {
			t.Errorf("find %q: %d bytes, want %d", word, all.Len(), len(want))
		}
	}
}

// TestReadFileGetsPast: a line that is too long for the model by itself, does not
// hold up what is below: each time it is told to go on further down.
func TestReadFileGetsPast(t *testing.T) {
	r := newReader(t, map[string]string{"wide": strings.Repeat(strings.Repeat("order 48213 ok "+strings.Repeat("9f3a", 50), 40)+"\n", 5)})
	r.turn.Truncation = excerpt.InTokens(300)
	for _, args := range []m{{"path": "wide", "find": "ok"}, {"path": "wide", "offset": 1}} {
		for at, times := 0, 0; ; times++ {
			_, says, _ := strings.Cut(r.read(t.Context(), args).Text, "\n\n(")
			_, next, more := strings.Cut(says, "Go on with offset ")
			if !more {
				if times != 4 {
					t.Errorf("%v: it was at the end %d times later", args, times)
				}
				break
			}
			var n int
			if _, err := fmt.Sscanf(next, "%d.", &n); err != nil || n <= at || times > 5 {
				t.Fatalf("at line %d: %s, %v", at, says, err)
			}
			at, args["offset"] = n, n
		}
	}
}

// TestReadFileOfSavedOutput: what the session saved, and nobody else's, though
// it is not below the working directory; when it is gone, the model hears so. A
// script gets all of it.
func TestReadFileOfSavedOutput(t *testing.T) {
	r := newReader(t, nil)
	kept := r.turn.Outputs.Save(rowsOf(20_000))
	if got := r.read(t.Context(), m{"path": kept.Path, "offset": 15_000, "limit": 1}).Text; got != "case 15000 ok 0.25s\n\n(Line 15000 of 20000. Go on with offset 15001.)" {
		t.Errorf("%s", got)
	}
	inScript := context.WithValue(t.Context(), scriptKey{}, true)
	if got := r.read(inScript, m{"path": kept.Path}).Text; got != rowsOf(20_000) {
		t.Errorf("a script gets %d bytes", len(got))
	}
	theirs := spill.Open(filepath.Join(filepath.Dir(filepath.Dir(kept.Path))), "other", nil, spill.Limits{}).Save("secret")
	if got := r.read(t.Context(), m{"path": theirs.Path}).Text; got != "error: that is an output another session saved: only this session's own can be read" {
		t.Errorf("another's: %s", got)
	}
	if err := os.Remove(kept.Path); err != nil {
		t.Fatal(err)
	}
	if got := r.read(t.Context(), m{"path": kept.Path, "find": "x"}).Text; !strings.HasPrefix(got, "error: the saved output is not there any more: somebody deleted it.") {
		t.Errorf("deleted: %s", got)
	}
	r.turn.Outputs = nil // a session that saves nothing
	if got := r.read(t.Context(), m{"path": kept.Path}).Text; !strings.HasSuffix(got, "path escapes from parent") {
		t.Errorf("%s", got)
	}
}
