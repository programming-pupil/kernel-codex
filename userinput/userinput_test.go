package userinput

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
)

// flat is a PNG of w by h pixels, all black.
func flat(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// shape is content for comparing: a picture is its size.
func shape(content []codexapi.ContentPart) []string {
	var out []string
	for _, p := range content {
		if p.Type == "input_image" {
			out = append(out, images.Describe(p.ImageURL)[:len("PNG, 64x48")])
			continue
		}
		out = append(out, p.Text)
	}
	return out
}

// TestMessage: pictures go between labels, numbered in the message, in the
// order they were given; an empty text goes nowhere.
func TestMessage(t *testing.T) {
	a, b := flat(t, 64, 48), flat(t, 32, 16)
	for _, tt := range []struct {
		name string
		in   Input
		want []string
	}{
		{"nothing", nil, nil},
		{"an empty text", Words(""), nil},
		{"words", Words("看看"), []string{"看看"}},
		{"a picture from memory", Input{Image(a), Text("这是什么？")},
			[]string{"<image name=[Image #1]>", "PNG, 64x48", "</image>", "这是什么？"}},
		{"two files, words between", Input{{Path: "a.png", Image: a}, Text("和"), {Path: "图/b.png", Image: b}, Text("")},
			[]string{`<image name=[Image #1] path="a.png">`, "PNG, 64x48", "</image>", "和",
				`<image name=[Image #2] path="图/b.png">`, "PNG, 32x16", "</image>"}},
		{"a name that would end the label", Input{{Path: "a\">\nrm -rf.png", Image: a}},
			[]string{`<image name=[Image #1] path="a\">\nrm -rf.png">`, "PNG, 64x48", "</image>"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			it := tt.in.Message()
			if it.Type != "message" || it.Role != "user" {
				t.Errorf("made a %s of %s", it.Type, it.Role)
			}
			if got := shape(it.Content); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestLoadTakesTheFileAsItIs: Load reads each file once; what happens to
// it later changes nothing.
func TestLoadTakesTheFileAsItIs(t *testing.T) {
	path, want := filepath.Join(t.TempDir(), "a.png"), flat(t, 64, 48)
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	in := Input{File(path), Text("看看")}
	got, err := in.Load(images.High)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got[0].Path != path || !bytes.Equal(got[0].Image, want) || got[1].Text != "看看" {
		t.Errorf("loaded %.200v", got)
	}
	if again, err := got.Load(images.High); err != nil || !reflect.DeepEqual(again, got) {
		t.Errorf("loaded again: %v", err)
	}
	if in[0].Image != nil {
		t.Error("Load changed the Input it was given")
	}
	if n := got.Pictures(); n != 1 {
		t.Errorf("%d pictures", n)
	}
}

// TestLoadRefuses: what cannot be sent is found out here, with a reason
// for the user.
func TestLoadRefuses(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	whole := flat(t, 64, 48)
	// Its size is what the error says: told by looking, not by reading
	// till there is too much.
	huge := write("huge.png", nil)
	if err := os.Truncate(huge, 200<<20); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		in   Input
		want string
	}{
		{"no such file", Input{File(filepath.Join(dir, "none.png"))}, "no such file or directory"},
		{"a folder", Input{File(dir)}, "is not a file"},
		{"a PDF called PNG", Input{File(write("a.png", []byte("%PDF-1.7\n")))}, "a.png: its content is not an image but application/pdf"},
		{"cut short", Input{Text("看看"), File(write("cut.png", whole[:len(whole)/2]))}, "cut.png: the image is broken"},
		{"200 MiB", Input{File(huge)}, "huge.png is too large: 209715200 bytes, more than"},
		{"empty", Input{File(write("empty.png", nil))}, "empty.png: its content is not an image but text/plain"},
		{"bytes that are none", Input{Image([]byte("hello"))}, "attach image: its content is not an image but text/plain"},
		{"no bytes", Input{Image(nil)}, "attach image: its content is not an image"},
		{"too many words", Words(strings.Repeat("字", MaxTextChars+1)), "the message is too long: 1048577 characters, more than 1048576"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in, err := tt.in.Load(images.High)
			if err == nil || !strings.Contains(err.Error(), tt.want) || in != nil {
				t.Errorf("Load: %.300v, %v, want %q", in, err, tt.want)
			}
		})
	}
	if _, err := Words(strings.Repeat("字", MaxTextChars+1)).Load(images.High); !errors.Is(err, ErrTooLong) {
		t.Errorf("not ErrTooLong: %v", err)
	}
	if _, err := Words(strings.Repeat("字", MaxTextChars)).Load(images.High); err != nil {
		t.Errorf("as many as may be: %v", err)
	}
}

// TestSaid: the labels, and what stands between them, are not what the
// person said. Words that only look like a label are.
func TestSaid(t *testing.T) {
	text := codexapi.TextPart
	pic := codexapi.ImagePart(images.FileURL(flat(t, 8, 8)))
	two := Input{{Path: "a.png", Image: flat(t, 8, 8)}, Image(flat(t, 8, 8)), Text("哪张对？")}
	for _, tt := range []struct {
		name     string
		content  []codexapi.ContentPart
		words    []string
		pictures int
	}{
		{"nothing", nil, nil, 0},
		{"words", []codexapi.ContentPart{text("看看"), text("这里")}, []string{"看看", "这里"}, 0},
		{"the model's", []codexapi.ContentPart{{Type: "output_text", Text: "好"}}, []string{"好"}, 0},
		{"two pictures", two.Message().Content, []string{"哪张对？"}, 2},
		{"made smaller", []codexapi.ContentPart{text(openLabel(1, "a.png")), pic,
			text("The image was resized from 7000x64 to 6000x55 pixels."), text(closeLabel), text("看看")}, []string{"看看"}, 1},
		{"no label", []codexapi.ContentPart{pic, text("看看")}, []string{"看看"}, 1},
		{"words that look like one", []codexapi.ContentPart{text("<image name=[Image #1]>"), text("</image>")},
			[]string{"<image name=[Image #1]>", "</image>"}, 0},
		{"labels around words", []codexapi.ContentPart{text("<image name=[Image #1]>"), text("就是这个"), text("</image>")},
			[]string{"<image name=[Image #1]>", "就是这个", "</image>"}, 0},
		{"a label that never ends", []codexapi.ContentPart{text(openLabel(1, "")), pic, text("看看")},
			[]string{"<image name=[Image #1]>", "看看"}, 1},
		{"replies to questions", []codexapi.ContentPart{text(ask.Message(ask.Posted{ID: "x", Title: "删吗？"}.Reply("留着")))}, []string{"> 删吗？\n\n留着"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			words, n := Said(tt.content)
			if !reflect.DeepEqual(words, tt.words) || n != tt.pictures {
				t.Errorf("got %q and %d pictures, want %q and %d", words, n, tt.words, tt.pictures)
			}
		})
	}
}

// TestByKcodex: what kcodex writes in the user's place, they did not say; a
// message of theirs that has such marks in it, they did. Lesson 80.
func TestByKcodex(t *testing.T) {
	where := fragment.New(fragment.EnvironmentContext, "\n  <cwd>/w</cwd>\n").Content
	rules := fragment.New(fragment.AgentsMD, " for /w\n\n<INSTRUCTIONS>\n用中文回答。\n").Content // Lesson 81
	for name, content := range map[string][]codexapi.ContentPart{
		"where they work": where, "a turn stopped": fragment.Aborted(false, nil).Content,
		"a command of theirs": fragment.ShellCommand("ls", 0, time.Second, "a").Content, "the rules there": rules,
	} {
		if words, _ := Said(content); !ByKcodex(content) || words != nil {
			t.Errorf("%s: taken for the user's: %q", name, words)
		}
	}
	text := codexapi.TextPart
	for name, content := range map[string][]codexapi.ContentPart{
		"nothing": nil, "words": {text("在吗")}, "a question about it": {text(where[0].Text + "\n这是什么？")}, "one about the rules": {text(rules[0].Text + "\n改短一点")},
		"two parts": {where[0], text("这是什么？")}, "the model's": {{Type: "output_text", Text: where[0].Text}},
	} {
		if words, _ := Said(content); ByKcodex(content) || len(words) != len(content) {
			t.Errorf("%s: taken for kcodex's; said %q", name, words)
		}
	}
}

// TestReplies: a message is replies only if that is all there is in it.
func TestReplies(t *testing.T) {
	text := codexapi.TextPart
	r := ask.Posted{ID: "x", Title: "删吗？"}.Reply("留着")
	m := text(ask.Message(r))
	if rs, ok := Replies([]codexapi.ContentPart{m}); !ok || !reflect.DeepEqual(rs, []ask.Reply{r}) {
		t.Errorf("replies: %+v, %v", rs, ok)
	}
	for name, content := range map[string][]codexapi.ContentPart{
		"nothing": nil, "words": {text("留着")}, "replies and words": {m, text("先别动")},
		"the model's": {{Type: "output_text", Text: m.Text}},
	} {
		if rs, ok := Replies(content); ok {
			t.Errorf("%s: taken for replies: %+v", name, rs)
		}
	}
}

// TestLabelPath: the path comes back as it was given, whatever is in it;
// words that only look like a label have none.
func TestLabelPath(t *testing.T) {
	for _, path := range []string{"cup.png", `C:\a "b"> path=.png`, "a\nb.png", "杯子.png", ""} {
		in := Input{Part{Path: path, Image: []byte("x")}}
		if got := LabelPath(in.Message().Content[0]); got != path {
			t.Errorf("%q: %q", path, got)
		}
	}
	for _, text := range []string{"cup.png", `<image name=[Image #1] path=cup.png>`, `<image name=[Image #1] path="cup.png`, `say path="cup.png">`} {
		if got := LabelPath(codexapi.TextPart(text)); got != "" {
			t.Errorf("%q: %q", text, got)
		}
	}
}
