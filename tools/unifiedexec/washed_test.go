package unifiedexec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/wash"
)

// progress is a bar drawn from hundredth from to hundredth to of one per cent,
// each time over the last.
func progress(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "\r\x1b[2K\x1b[36mtill\x1b[0m [%-50s] %6.2f%% 店", strings.Repeat("#", i/200), float64(i)/100)
	}
	return b.String()
}

// washing is saving, of a command whose output is washed.
func washing(t *testing.T, m *Manager, fs *fakeStarts, f *spill.Folder) (*fake, Command) {
	t.Helper()
	fake, c := saving(t, m, fs, f)
	fake.pending = newKept(true)
	return fake, c
}

// TestWashedAcrossPolls: a command read in the middle of its progress says how
// far it is, and the next time how far then. The file has all of it, as it was
// written, and a script gets that too.
func TestWashedAcrossPolls(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	const refused = "connect: refused\n"
	said := []string{
		"get till\n" + progress(0, 4500) + " \x1b[3", // and it is read in the middle of a code
		"6m" + progress(4501, 9999) + "\r\x1b[2K\x1b[32m+\x1b[0m till\n" + strings.Repeat(refused, 70),
		strings.Repeat(refused, 900) + "\x1b]0;done\a" + "gave up\x1b[3",
	}
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f, c := washing(t, m, fs, folder)
		go func() {
			f.say(said[0])
			time.Sleep(4 * time.Second)
			f.say(said[1])
			time.Sleep(minEmptyYield)
			f.say(said[2])
			f.end(1)
		}()
		out, err := m.Run(t.Context(), c, 500*time.Millisecond)
		bar := func(n int, at string) string { return fmt.Sprintf("till [%-50s] %s%% 店", strings.Repeat("#", n), at) }
		for i, want := range []string{
			"get till\n" + bar(22, " 45.00") + " \n\n" + wash.InColor,
			"+ till\n" + refused + wash.Note(1, 70) + "\n" + wash.InColor,
			refused + wash.Note(1, 900) + "gave up[3", // no code: no more comes
		} {
			if i > 0 {
				out, err = m.Write(t.Context(), out.SessionID, "", minEmptyYield)
			}
			if err != nil {
				t.Fatal(err)
			}
			s := report(out)
			if _, got, _ := strings.Cut(s, "Output:\n"); got != want {
				t.Errorf("%d. the model reads %q\nwant %q", i, got, want)
			}
			if out.OriginalTokens > 60 || !strings.Contains(s, fmt.Sprintf("Original token count: %d\n", out.OriginalTokens)) {
				t.Errorf("%d. %d tokens, says %s", i, out.OriginalTokens, s)
			}
			if got := out.Data(nil).Output; got != said[i] {
				t.Errorf("%d. a script gets %d bytes, want %d", i, len(got), len(said[i]))
			}
		}
	})
	if got := files(t, folder); len(got) != 0 {
		t.Errorf("nothing was cut, and there is %v", got)
	}
}

// TestWashedBeforeItIsKept: what a command says among megabytes of progress is
// there, for it is washed before anything is dropped.
func TestWashedBeforeItIsKept(t *testing.T) {
	var in, want strings.Builder
	for i := range 10 {
		in.WriteString(progress(0, 9999))
		fmt.Fprintf(&in, "\r\x1b[2Kpackage %d: checked\n", i)
		fmt.Fprintf(&want, "package %d: checked\n", i)
	}
	if in.Len() < 3*maxOutputBytes {
		t.Fatalf("%d bytes are few", in.Len())
	}
	run := func(washed bool) Output {
		m, fs := fakeManager(t)
		f := fs.next()
		f.pending = newKept(washed)
		for s := in.String(); s != ""; {
			n := min(len(s), 32<<10)
			f.say(s[:n])
			s = s[n:]
		}
		f.end(0)
		out, err := m.Run(t.Context(), Command{Line: "fake"}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := run(true)
	if out.text != want.String() || out.omitted != 0 {
		t.Errorf("%d bytes dropped, and %q", out.omitted, out.text)
	}
	if got := out.Data(nil).Output; !strings.Contains(got, " bytes omitted ...") || len(got) < maxOutputBytes {
		t.Errorf("a script gets %d bytes", len(got))
	}
	if out := run(false); out.omitted == 0 || strings.Contains(out.text, "package 5") {
		t.Errorf("not washed, %d bytes are dropped", out.omitted)
	}
}

// TestWashedAndCut: what is too long for all that is cut as ever. The numbers
// are of what is to be seen, but those of the file: it has what was written, and
// the model is told so.
func TestWashedAndCut(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	raw := progress(0, 300) + "\r\x1b[2K" + strings.Repeat("again\n", 500) + rows(1, 1000)
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f, c := washing(t, m, fs, folder)
		f.say("one\ntwo\n")
		out, err := m.Run(t.Context(), c, time.Second)
		if err != nil || report(out) == "" {
			t.Fatal(err)
		}
		f.say(raw)
		f.end(0)
		if out, err = m.Write(t.Context(), out.SessionID, "", time.Second); err != nil {
			t.Fatal(err)
		}
		s := report(out)
		seen := wash.String(raw)
		path := filepath.Join(folder.Dir(), "1.txt")
		for _, want := range []string{
			fmt.Sprintf("Original token count: %d\n", excerpt.Tokens(seen)),
			fmt.Sprintf("Warning: truncated output (original token count: %d)\nTotal output lines: 1002\n\nagain\n%scase 00001 ok", excerpt.Tokens(seen), wash.Note(1, 500)),
			fmt.Sprintf("case 01000 ok 订单 07000 ............\n\n%s\nThis is from line 3 to line 1,502; all of it as it was written (1,502 lines, %s bytes) is in %s: ", wash.InColor, spill.Thousands(int64(8+len(raw))), path),
		} {
			if !strings.Contains(s, want) {
				t.Errorf("no %q in\n%s\n…\n%s", want, s[:300], s[len(s)-400:])
			}
		}
		if !excerpt.Fits(s, excerpt.Gate(excerpt.InTokens(2000))) {
			t.Errorf("%d tokens: the gate would cut it again", excerpt.Tokens(s))
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "one\ntwo\n"+raw {
			t.Errorf("%v, %d bytes in the file", err, len(b))
		}
	})
}

// TestOnlyColor: where there is nothing to read there is nothing to say.
func TestOnlyColor(t *testing.T) {
	k := newKept(true)
	_, _ = k.Write([]byte("\x1b[32m\x1b[K\x1b[m"))
	if p := k.take(false); p.color != "" || p.text() != "" {
		t.Errorf("%q, and %q", p.text(), p.color)
	}
	_, _ = k.Write([]byte("found\n"))
	if p := k.take(true); p.color != "" || p.text() != "found\n" { // it was asked
		t.Errorf("%q, and %q", p.text(), p.color)
	}
}

// TestWhatIsSaidFits: with the word on the colors, and where all of it is, as long
// as that may be (spill.Folder.Worth), the answer goes through the gate as it is.
func TestWhatIsSaidFits(t *testing.T) {
	for _, n := range []int64{300, 500, 1000, 3000} {
		note := strings.Repeat("it is in /a; ", int(n)/13)
		for size := int(n) / 2; size < 3*int(n); size += 7 {
			text := strings.Repeat("ab, ", size)
			head := "Chunk ID: abcdef\n"
			l := excerpt.InTokens(n)
			s, cut := said(text, 0, excerpt.Tokens(text), l, l, head, wash.InColor, func(*codexapi.Cut) string { return note })
			if !excerpt.Fits(head+s, excerpt.Gate(l)) {
				t.Fatalf("%d of %d tokens: %d", size, n, excerpt.Tokens(head+s))
			}
			if want := wash.InColor + map[bool]string{true: "\n" + note}[cut.Of > 0]; !strings.HasSuffix(s, "\n"+want) {
				t.Fatalf("%d of %d tokens: …%q", size, n, s[max(0, len(s)-300):])
			}
		}
	}
}

// TestInColorFits: the word on the colors is there whatever the model keeps of an
// output, and never makes it so long that the gate cuts it.
func TestInColorFits(t *testing.T) {
	for _, n := range []int64{10, 40, 100, 300, 1000} {
		for size := range 3 * int(n) {
			out := Output{Wall: 299 * time.Second, ChunkID: "abcdef", SessionID: 123456, text: strings.Repeat("ab, ", size), color: wash.InColor}
			out.OriginalTokens = excerpt.Tokens(out.text)
			s := out.Text(1<<30, excerpt.InTokens(n))
			if !excerpt.Fits(s, excerpt.Gate(excerpt.InTokens(n))) {
				t.Fatalf("%d of %d tokens: %d", size, n, excerpt.Tokens(s))
			}
			if !strings.HasSuffix(s, wash.InColor) {
				t.Fatalf("%d of %d tokens: %q", size, n, s)
			}
		}
	}
}

// TestCaptureWashed: the user gets their command's output as it came, the model
// washed; asked twice, it is the same.
func TestCaptureWashed(t *testing.T) {
	c := NewCapture()
	c.Wash()
	raw := progress(0, 3) + "\n\x1b[31mno\x1b[0m\n" + strings.Repeat("x\n", 200)
	for i := range len(raw) {
		_, _ = c.Write([]byte(raw[i : i+1]))
	}
	want := fmt.Sprintf("it took long\ntill [%-50s]   0.03%% 店\nno\nx\n%s\n%s", "", wash.Note(1, 200), wash.InColor)
	for range 2 {
		if got := c.Cut("it took long\n", excerpt.InTokens(1000)); got != want {
			t.Errorf("the model reads %q\nwant %q", got, want)
		}
		if got := c.String(); got != raw {
			t.Errorf("the user reads %q", got)
		}
	}
}
