package shorten_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/spill"
)

const note = "All of it (86 lines, 2,593 bytes) is in /home/u/tool_outputs/s1/3.txt: search it with rg, or read a part of it with sed -n."

const ran = "Chunk ID: 6ba5a2\nWall time: 0.0487 seconds\nProcess exited with code 1\nOriginal token count: 2809\nOutput:\n"

// TestText: how it went stays, and what went wrong, no more than ten lines of it; and where
// all of it is.
func TestText(t *testing.T) {
	const gone = "[kcodex: an older result, moved out of the conversation to save room. " + note
	const again = " To run the command again shows how things are now, which may be something else.]"
	var many, ten strings.Builder
	for i := range 12 {
		fmt.Fprintf(&many, "ok %d\r\nFAIL: test_%d\r\n", i, i)
		if i < 10 {
			fmt.Fprintf(&ten, "FAIL: test_%d\n", i)
		}
	}
	other := "All of it (9,000 lines, 480,000 bytes) is in /home/u/tool_outputs/s1/1.txt: search it with rg, or read a part of it with sed -n."
	for _, tt := range []struct{ name, text, want string }{
		{"nothing went wrong", ran + "def total(cart):\n    return 1\n", ran + gone + again},
		{"some did", ran + "ok 1\nFAIL: test_place\nsecond\nTimeoutError: 30s\nno error_code here\n付款超时，已扣款\n", ran +
			"Lines of it that speak of something wrong:\nFAIL: test_place\n付款超时，已扣款\n" + gone + again},
		{"a lot", ran + many.String(), ran + "Lines of it that speak of something wrong, the first 10 of 12:\n" + ten.String() + gone + again},
		{"it runs on", "Chunk ID: 1\nWall time: 1.0 seconds\nProcess running with session ID 7\nOriginal token count: 9\nOutput:\nlistening\n",
			"Chunk ID: 1\nWall time: 1.0 seconds\nProcess running with session ID 7\nOriginal token count: 9\nOutput:\n" + gone + again},
		{"a script", "Script running with cell ID 3\nWall time 0.1 seconds\nOutput:\nx\n" + other + "\ny",
			"Script running with cell ID 3\nWall time 0.1 seconds\nOutput:\n" + other + "\n" + gone + again},
		{"another tool", "Output:\nerror: none\n", "Lines of it that speak of something wrong:\nerror: none\n" + gone + " To call it again shows how things are now, which may be something else.]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := shorten.Text(tt.text, note, false)
			if got != tt.want {
				t.Errorf("got\n%s\nwant\n%s", got, tt.want)
			}
			if !shorten.Done(got) || !shorten.Aged(got) || shorten.Done(tt.text) {
				t.Error("it is not told from what it was")
			}
			if said := spill.Notes(got); len(said) == 0 || said[len(said)-1].Path != "/home/u/tool_outputs/s1/3.txt" || said[len(said)-1].Lines != 86 {
				t.Errorf("the model is told of %+v", said)
			}
		})
	}
}

// TestTextOfAPart: what was too long as it came in says so, and has the note it had, once.
func TestTextOfAPart(t *testing.T) {
	got := shorten.Text(ran+excerpt.Warning(48_000)+"Total output lines: 86\n\na\n…\nz\n\n"+note, note, true)
	if want := ran + "[kcodex: an older result, of which you had a part, moved out of the conversation to save room. " + note + " To run"; !strings.HasPrefix(got, want) {
		t.Errorf("got\n%s", got)
	}
	if !shorten.Done(got) || shorten.Aged(got) || len(spill.Notes(got)) != 1 {
		t.Errorf("Done %v, Aged %v, %+v", shorten.Done(got), shorten.Aged(got), spill.Notes(got))
	}
}

// TestLongLine: of a line that has no end, the start stays, and no half of a character.
func TestLongLine(t *testing.T) {
	got := shorten.Text(ran+"error: "+strings.Repeat("错", 5_000), note, false)
	if !utf8.ValidString(got) || len(got) > 1_000 || !strings.Contains(got, "error: 错错") || !strings.Contains(got, "错…\n[kcodex") {
		t.Errorf("%d bytes: %.400s", len(got), got)
	}
}

func TestPicture(t *testing.T) {
	for _, path := range []string{"shots/a b.png", "/tmp/图.png"} {
		text := "It is 800 by 600.\n" + shorten.Picture(path)
		if got := shorten.PictureIn(text); got != path || !shorten.Done(text) || shorten.Aged(text) {
			t.Errorf("%q: the path is %q", text, got)
		}
	}
	for _, text := range []string{"", "a.png", shorten.Text(ran+"x", note, false), strings.TrimSuffix(shorten.Picture("a.png"), "]")} {
		if got := shorten.PictureIn(text); got != "" {
			t.Errorf("%q has the picture %q", text, got)
		}
	}
}

// TestBody: what goes into the file is what the tool said, and not how it went.
func TestBody(t *testing.T) {
	for text, want := range map[string]string{
		ran + "a\nOutput:\nb\n": "a\nOutput:\nb\n",
		"Output:\nb\n":          "Output:\nb\n",
		"Script completed\nWall time 0.1 seconds\nOutput:\nx": "x",
		"Wall time: soon": "Wall time: soon",
	} {
		if got := shorten.Body(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
