package imagegen_test

import (
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/imagegen"
)

var cup = apitest.Picture(8, 8, color.White)

// TestRequest: what is not set is the course's default; the background is
// always said.
func TestRequest(t *testing.T) {
	r := imagegen.Config{}.Request("a mug", false)
	if r.Model != "gpt-image-2.6-sunburst" || r.Quality != "medium" || r.Size != "auto" || r.Background != "opaque" || r.Prompt != "a mug" {
		t.Errorf("%+v", r)
	}
	r = imagegen.Config{Model: "m", Quality: "low", Size: "1024x640"}.Request("a mug", true)
	if r.Model != "m" || r.Quality != "low" || r.Size != "1024x640" || r.Background != "transparent" {
		t.Errorf("%+v", r)
	}
	if n := (imagegen.Config{}).Most(); n != 10 {
		t.Errorf("most %d", n)
	}
	if n := (imagegen.Config{MaxPerTurn: 2}).Most(); n != 2 {
		t.Errorf("most %d", n)
	}
}

func TestCheck(t *testing.T) {
	for _, c := range []imagegen.Config{{}, {Quality: "auto", Size: "auto"}, {Quality: "high", Size: "1536x1024", MaxPerTurn: 1}} {
		if err := c.Check(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for want, c := range map[string]imagegen.Config{
		`quality "best" is none of low, medium, high, xhigh, max, auto`:         {Quality: "best"},
		`size "big" is neither "auto" nor two numbers like "1024x1024"`:         {Size: "big"},
		`size "1024x1024\n" is neither "auto" nor two numbers like "1024x1024"`: {Size: "1024x1024\n"},
		"the most pictures in a turn cannot be less than 0":                     {MaxPerTurn: -1},
	} {
		if err := c.Check(); err == nil || err.Error() != want {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// TestSave: each session has a directory of its own, which nobody else may
// read; a name out of an id stays in it; and no file is written over, also
// when two calls of the same name are done at once.
func TestSave(t *testing.T) {
	c := imagegen.Config{Dir: filepath.Join(t.TempDir(), "pictures")}
	path, err := c.Save("s-1", "call_1", cup)
	if err != nil || path != filepath.Join(c.Dir, "s-1", "call_1.png") {
		t.Fatalf("%q, %v", path, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(cup) {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700 | os.ModeDir} {
		if info, err := os.Stat(p); err != nil || info.Mode() != want {
			t.Errorf("%s: %v, %v", p, info.Mode(), err)
		}
	}
	for id, want := range map[string]string{"../../x": "______x.png", "": "image.png", "a/b": "a_b.png", strings.Repeat("n", 300): strings.Repeat("n", 100) + ".png"} {
		if path, err := c.Save("../s", id, cup); err != nil || path != filepath.Join(c.Dir, "___s", want) {
			t.Errorf("%.20q: %q, %v", id, path, err)
		}
	}
	paths := make([]string, 8)
	var wg sync.WaitGroup
	for i := range paths {
		wg.Go(func() { paths[i], _ = c.Save("s-1", "call_1", apitest.Picture(i+1, 1, color.Black)) })
	}
	wg.Wait()
	for i, p := range paths {
		if b, err := os.ReadFile(p); err != nil || string(b) != string(apitest.Picture(i+1, 1, color.Black)) {
			t.Errorf("picture %d: %s is another, %v", i, p, err)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != string(cup) {
		t.Error("the first picture was written over")
	}
}

// TestSaveFails: no directory, or one that cannot be made, is an error,
// and leaves nothing behind.
func TestSaveFails(t *testing.T) {
	if _, err := (imagegen.Config{}).Save("s", "c", cup); !errors.Is(err, imagegen.ErrNoDir) {
		t.Error(err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if path, err := (imagegen.Config{Dir: file}).Save("s", "c", cup); err == nil || path != "" {
		t.Errorf("%q, %v", path, err)
	}
}

func TestExtension(t *testing.T) {
	for file, want := range map[string]string{string(cup): ".png", "\xff\xd8\xff\xe0": ".jpg", "RIFF\x00\x00\x00\x00WEBPVP8 ": ".webp", "<html>": "", "": ""} {
		if got := imagegen.Extension([]byte(file)); got != want {
			t.Errorf("%.8q: %q", file, got)
		}
	}
}
