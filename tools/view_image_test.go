package tools_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/tools"
)

// encoded is a small gray picture, as encode writes it.
func encoded(t *testing.T, encode func(io.Writer, image.Image) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := encode(&b, image.NewGray(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func asPNG(w io.Writer, m image.Image) error  { return png.Encode(w, m) }
func asJPEG(w io.Writer, m image.Image) error { return jpeg.Encode(w, m, nil) }
func asGIF(w io.Writer, m image.Image) error  { return gif.Encode(w, m, nil) }

// TestViewImage: a picture comes back as its file has it, whatever the
// file is called; everything else is an error that says what is there
// instead. Lesson 59.
func TestViewImage(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"a.png":        encoded(t, asPNG),
		"b.jpg":        encoded(t, asJPEG),
		"c.gif":        encoded(t, asGIF),
		"photo.png":    encoded(t, asJPEG), // a JPEG by another name
		"notes.png":    []byte("今天要做的事\n"),
		"half.png":     encoded(t, asPNG)[:40],
		"d.webp":       []byte("RIFF\x24\x00\x00\x00WEBPVP8 "),
		"sub/deep.png": encoded(t, asPNG),
	}
	for name, b := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Longer than a file may be: a hole, no room on the disk. It is told by
	// its size, not read: the error says all of it.
	long, err := os.Create(filepath.Join(dir, "long.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer long.Close()
	if err := long.Truncate(200 << 20); err != nil {
		t.Fatal(err)
	}

	r := tools.MustRegistry(tools.ViewImage(nil))
	if !r.Parallel("view_image") {
		t.Error("its calls run alone")
	}
	ctx := tools.WithTurn(t.Context(), tools.Turn{Cwd: dir, Images: images.Original})
	for _, tt := range []struct {
		path, mime, file string // the kind it says, and which file it shows
		err              string // or the error, {dir} for dir
	}{
		{"a.png", "image/png", "a.png", ""},
		{"b.jpg", "image/jpeg", "b.jpg", ""},
		{"c.gif", "image/gif", "c.gif", ""}, // the session makes it a PNG
		{"photo.png", "image/jpeg", "photo.png", ""},
		{"sub/../a.png", "image/png", "a.png", ""},
		{filepath.Join(dir, "sub", "deep.png"), "image/png", "sub/deep.png", ""},
		{"notes.png", "", "", "unable to process image: its content is not an image but text/plain"},
		{"half.png", "", "", "unable to process image: the image is broken: unexpected EOF"},
		{"d.webp", "", "", "unable to process image: its format is image/webp, which cannot be read here: convert it to PNG or JPEG first"},
		{"long.png", "", "", "unable to process image: too large: the file has 209715200 bytes, more than 82837504"},
		{"none.png", "", "", "unable to locate image at `{dir}/none.png`: no such file or directory"},
		{"sub", "", "", "image path `{dir}/sub` is not a file"},
		{"", "", "", "image path `{dir}` is not a file"},
		{os.DevNull, "", "", "image path `" + os.DevNull + "` is not a file"},
	} {
		args, _ := json.Marshal(map[string]string{"path": tt.path})
		out, ok := r.RunOutput(ctx, call("view_image", string(args)))
		if tt.err != "" {
			if want := "error: " + strings.ReplaceAll(tt.err, "{dir}", dir); ok || out.Text != want || out.Parts != nil {
				t.Errorf("%s: %v %q, want %q", tt.path, ok, out, want)
			}
			continue
		}
		if want := images.DataURL(tt.mime, files[tt.file]); !ok || !reflect.DeepEqual(out, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(want)}}) {
			t.Errorf("%s: %v %.200q", tt.path, ok, out)
		}
	}
}

// TestViewImageBelowRoot: with a root it shows what is below it and
// nothing else, as read_file reads: a path out of it, a full path, and a
// link that leads out are refused.
func TestViewImageBelowRoot(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"in/a.png", "out.png"} {
		if err := os.MkdirAll(filepath.Join(dir, "in"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), encoded(t, asPNG), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "out.png"), filepath.Join(dir, "in", "link.png")); err != nil {
		t.Skip(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, "in"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r := tools.MustRegistry(tools.ViewImage(root))
	ctx := tools.WithTurn(t.Context(), tools.Turn{Cwd: filepath.Join(dir, "in"), Images: images.High})
	if out, ok := r.RunOutput(ctx, call("view_image", `{"path":"a.png"}`)); !ok || !out.HasImage() {
		t.Errorf("a.png: %v %.200q", ok, out)
	}
	for _, p := range []string{"../out.png", filepath.Join(dir, "in", "a.png"), "link.png"} {
		args, _ := json.Marshal(map[string]string{"path": p})
		want := "error: unable to locate image at `" + p + "`: path escapes from parent"
		if out, ok := r.RunOutput(ctx, call("view_image", string(args))); ok || out.Text != want {
			t.Errorf("%s: %v %.200q, want %q", p, ok, out, want)
		}
	}
}

// TestViewImageRefused: in a turn whose model takes no pictures the call
// says so, and why, before it looks for the file.
func TestViewImageRefused(t *testing.T) {
	r := tools.MustRegistry(tools.ViewImage(nil))
	for why, want := range map[string]string{
		"": "error: view_image is not allowed because you do not support image inputs",
		"the Chat Completions API takes no images in the result of a tool": "error: view_image is not allowed because the Chat Completions API takes no images in the result of a tool",
	} {
		ctx := tools.WithTurn(t.Context(), tools.Turn{Cwd: t.TempDir(), NoImages: why})
		if out, ok := r.RunOutput(ctx, call("view_image", `{"path":"none.png"}`)); ok || out.Text != want {
			t.Errorf("%v %q, want %q", ok, out.Text, want)
		}
	}
}
