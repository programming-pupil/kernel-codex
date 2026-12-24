package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/tools"
)

var (
	white = apitest.Picture(64, 40, color.White)
	blue  = apitest.Picture(64, 40, color.RGBA{B: 200, A: 255})
	shot  = apitest.Picture(100, 50, color.Black)
)

// drawer is a turn that draws: it notes what it was asked, and answers
// with d and err.
type drawer struct {
	asked []tools.Drawing
	d     tools.Drawn
	err   error
	turn  tools.Turn
}

func (w *drawer) call(t *testing.T, tool tools.Tool, args string) (codexapi.Result, error) {
	t.Helper()
	turn := w.turn
	turn.Draw = func(_ context.Context, callID string, d tools.Drawing) (tools.Drawn, error) {
		if callID != "call_1" {
			t.Errorf("call %q", callID)
		}
		w.asked = append(w.asked, d)
		return w.d, w.err
	}
	return runTool(t, tool, turn, codexapi.Item{Type: "function_call", CallID: "call_1", Namespace: "image_gen", Name: "imagegen", Arguments: args})
}

// runTool runs call as a registry with tool does. What the model would read as
// an error comes back as one.
func runTool(t *testing.T, tool tools.Tool, turn tools.Turn, call codexapi.Item) (codexapi.Result, error) {
	t.Helper()
	reg, err := tools.NewRegistry(tool)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := reg.RunOutput(tools.WithTurn(context.Background(), turn), call)
	if !ok {
		return r, errors.New(strings.TrimPrefix(r.String(), "error: "))
	}
	return r, nil
}

// write puts files into a new directory.
func write(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestImageGen: a new picture. The model gets it, and the words that say
// where the file is and how to name it from now on.
func TestImageGen(t *testing.T) {
	w := &drawer{d: tools.Drawn{Image: white, Path: `/p/a "mug".png`}}
	r, err := w.call(t, tools.ImageGen(nil), `{"prompt":"a mug","transparent_background":true,"referenced_image_paths":[],"num_last_images_to_include":null}`)
	if err != nil {
		t.Fatal(err)
	}
	const said = `Saved to "/p/a \"mug\".png". To change this image later, give this path in ` + "`referenced_image_paths`" +
		`. To use it in a project, copy it there and leave this one where it is.`
	if len(r.Parts) != 2 || r.Parts[0].ImageURL != images.FileURL(white) || r.Parts[1].Text != said {
		t.Errorf("result %s", r)
	}
	if p := tools.SavedPath(r.Parts[1].Text); p != `/p/a "mug".png` {
		t.Errorf("path %q", p)
	}
	if len(w.asked) != 1 || w.asked[0].Prompt != "a mug" || !w.asked[0].Transparent || len(w.asked[0].From) != 0 {
		t.Errorf("asked %+v", w.asked)
	}
}

// TestImageGenLight: a photograph goes into the history as a JPEG, not as
// the PNG the server sent: every later request carries it.
func TestImageGenLight(t *testing.T) {
	photo, r := image.NewRGBA(image.Rect(0, 0, 64, 40)), rand.New(rand.NewPCG(1, 2))
	for i := range photo.Pix {
		if photo.Pix[i] = uint8(100 + r.IntN(40)); i%4 == 3 {
			photo.Pix[i] = 255
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, photo); err != nil {
		t.Fatal(err)
	}
	w := &drawer{d: tools.Drawn{Image: file.Bytes(), Path: "/p/1.png"}}
	got, err := w.call(t, tools.ImageGen(nil), `{"prompt":"a mug"}`)
	if err != nil {
		t.Fatal(err)
	}
	if light := images.Light(file.Bytes()); bytes.Equal(light, file.Bytes()) || got.Parts[0].ImageURL != images.FileURL(light) {
		t.Errorf("%d bytes became %.40q", file.Len(), got.Parts[0].ImageURL)
	}
}

// TestImageGenNotSaved: the picture is there all the same, and the model
// is told that the file is not, and what not to do about it.
func TestImageGenNotSaved(t *testing.T) {
	for why, want := range map[error]string{
		errors.New("no space left on device"): "The image could not be saved (no space left on device): it is in this conversation only. " +
			"Do not draw it again for that, it would be paid for again: tell the user.",
		imagegen.ErrNoDir: "The image is in this conversation only: this session saves no pictures. ",
	} {
		w := &drawer{d: tools.Drawn{Image: white, NotSaved: why}}
		r, err := w.call(t, tools.ImageGen(nil), `{"prompt":"a mug"}`)
		if err != nil || !r.HasImage() || r.Parts[1].Text != want || tools.SavedPath(r.Parts[1].Text) != "" {
			t.Errorf("%v: %s, %v", why, r, err)
		}
	}
}

// TestImageGenByPath: pictures named by path are read from the files, as
// they are there now, and named in what comes back.
func TestImageGenByPath(t *testing.T) {
	dir := write(t, map[string][]byte{"cup.png": white, "logo.png": shot, "notes.txt": []byte("not a picture")})
	w := &drawer{d: tools.Drawn{Image: blue, Path: "/p/2.png"}, turn: tools.Turn{Cwd: dir}}
	args, _ := json.Marshal(map[string]any{"prompt": "make it blue", "referenced_image_paths": []string{"cup.png", filepath.Join(dir, "logo.png")}})
	r, err := w.call(t, tools.ImageGen(nil), string(args))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(`Saved to "/p/2.png". It was made from "cup.png" and %q. To change`, filepath.Join(dir, "logo.png")); !strings.HasPrefix(r.Parts[1].Text, want) {
		t.Errorf("said %q", r.Parts[1].Text)
	}
	from := w.asked[0].From
	if len(from) != 2 || from[0].URL != images.FileURL(white) || from[1].URL != images.FileURL(shot) {
		t.Errorf("from %d pictures", len(from))
	}
	for args, want := range map[string]string{
		`{"prompt":"p","referenced_image_paths":["gone.png"]}`:                               "unable to locate image at `" + filepath.Join(dir, "gone.png") + "`: no such file or directory",
		`{"prompt":"p","referenced_image_paths":["notes.txt"]}`:                              "unable to process image at `notes.txt`: ",
		`{"prompt":"p","referenced_image_paths":["cup.png"],"num_last_images_to_include":1}`: "provide only one of `referenced_image_paths` or `num_last_images_to_include`",
		`{"prompt":"p","referenced_image_paths":["a","b","c","d","e","f"]}`:                  "at most 5 images can be changed at a time",
		`{"prompt":"p","num_last_images_to_include":6}`:                                      "at most 5 images can be changed at a time",
		`{"prompt":"p","num_last_images_to_include":-1}`:                                     "`num_last_images_to_include` cannot be less than 1",
		`{"prompt":"p","num_last_images_to_include":1}`:                                      "requested the last 1 conversation images, but only 0 were available",
		`{"prompt":"  "}`: "the prompt is empty: say what the image shows, or what to change",
		`{"prompt":"p"`:   "arguments are not valid JSON: ",
	} {
		w := &drawer{turn: tools.Turn{Cwd: dir}}
		if _, err := w.call(t, tools.ImageGen(nil), args); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
		if len(w.asked) != 0 {
			t.Errorf("%s: a picture was asked for", args)
		}
	}
}

// TestImageGenLast: "the last picture" is not drawn from where every one
// it takes in has a path that can be read: the model gets the paths. With
// one that has none, or whose file is gone, the number does it, oldest
// first, and what comes back says what was sent.
func TestImageGenLast(t *testing.T) {
	dir := write(t, map[string][]byte{"cup.png": white, "settings.png": shot})
	path := func(name string) string { return filepath.Join(dir, name) }
	cup := tools.Picture{URL: images.FileURL(white), Path: path("cup.png"), By: "made by image_gen.imagegen"}
	settings := tools.Picture{URL: images.FileURL(shot), Path: "settings.png", By: "the user sent"}
	pasted := tools.Picture{URL: images.FileURL(blue), By: "the user sent"}
	gone := tools.Picture{URL: images.FileURL(blue), Path: path("gone.png"), By: "from view_image"}
	const refused = "nothing was drawn, and nothing was paid for: these images have a path, so say which one you mean by its path, in `referenced_image_paths`. " +
		"The last images of the conversation, the newest first:\n"
	for _, tt := range []struct {
		name  string
		shown []tools.Picture
		n     int
		want  string // the error, or how what is said goes on
		from  []tools.Picture
	}{
		{"the screenshot is not what was meant", []tools.Picture{cup, settings}, 1,
			refused + `1. "settings.png", the user sent` + "\n" + fmt.Sprintf(`2. %q, made by image_gen.imagegen`, cup.Path), nil},
		{"both", []tools.Picture{pasted, cup, settings}, 2,
			refused + `1. "settings.png", the user sent` + "\n" + fmt.Sprintf(`2. %q, made by image_gen.imagegen`, cup.Path) +
				"\n3. an image the user sent (64x40), which has no file", nil},
		{"no path", []tools.Picture{cup, pasted}, 1, "It was made from an image the user sent (64x40), which has no file. ", []tools.Picture{pasted}},
		{"one of two has a path", []tools.Picture{cup, pasted}, 2,
			fmt.Sprintf("It was made from %q and an image the user sent (64x40), which has no file. ", cup.Path), []tools.Picture{cup, pasted}},
		{"the file is gone", []tools.Picture{cup, gone}, 1, "It was made from an image from view_image (64x40), which has no file. ", []tools.Picture{gone}},
		{"too few", []tools.Picture{cup}, 2, "requested the last 2 conversation images, but only 1 were available", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := &drawer{d: tools.Drawn{Image: white, Path: "/p/2.png"}, turn: tools.Turn{Cwd: dir, Shown: func() []tools.Picture { return tt.shown }}}
			r, err := w.call(t, tools.ImageGen(nil), fmt.Sprintf(`{"prompt":"make it blue","num_last_images_to_include":%d}`, tt.n))
			if tt.from == nil {
				if err == nil || err.Error() != tt.want || len(w.asked) != 0 {
					t.Errorf("%v; asked %d times", err, len(w.asked))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(r.Parts[1].Text, `Saved to "/p/2.png". `+tt.want) {
				t.Errorf("said %q", r.Parts[1].Text)
			}
			got := w.asked[0].From
			if len(got) != len(tt.from) {
				t.Fatalf("from %d pictures", len(got))
			}
			for i := range got {
				if got[i].URL != tt.from[i].URL {
					t.Errorf("picture %d is another", i)
				}
			}
		})
	}
}

// TestImageGenBelowRoot: a session without a shell reads pictures below
// its root, and the ones it made; view_image reads those too, and neither
// reads anything else.
func TestImageGenBelowRoot(t *testing.T) {
	work, made := write(t, map[string][]byte{"cup.png": white}), write(t, map[string][]byte{"call_1.png": blue})
	other := write(t, map[string][]byte{"secret.png": shot})
	for _, dir := range []string{made, work} {
		if err := os.Symlink(filepath.Join(other, "secret.png"), filepath.Join(dir, "link.png")); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	turn := tools.Turn{Cwd: work, Pictures: made, Images: images.High}
	for path, ok := range map[string]bool{
		"cup.png": true, filepath.Join(work, "cup.png"): true, filepath.Join(made, "call_1.png"): true,
		filepath.Join(other, "secret.png"): false, filepath.Join(made, "link.png"): false,
		filepath.Join(work, "link.png"): false, filepath.Join(work, "..", "cup.png"): false,
		filepath.Join(made, "..", filepath.Base(other), "secret.png"): false, made: false,
	} {
		args, _ := json.Marshal(map[string]any{"prompt": "p", "referenced_image_paths": []string{path}})
		w := &drawer{d: tools.Drawn{Image: white, Path: "/p/2.png"}, turn: turn}
		if _, err := w.call(t, tools.ImageGen(root), string(args)); (err == nil) != ok {
			t.Errorf("imagegen %s: %v", path, err)
		}
		view, _ := json.Marshal(map[string]string{"path": path})
		if path == filepath.Join(work, "cup.png") {
			continue // view_image wants it from root
		}
		_, err := runTool(t, tools.ViewImage(root), turn, codexapi.Item{Type: "function_call", CallID: "c", Name: "view_image", Arguments: string(view)})
		if (err == nil) != ok {
			t.Errorf("view_image %s: %v", path, err)
		}
	}
}

// TestImageGenSpec: the model gets the name, the schema of Codex and a
// description that says what a call costs; and the tool says of itself
// that its calls may run at once, and finish when the turn is stopped.
func TestImageGenSpec(t *testing.T) {
	tool := tools.ImageGen(nil)
	spec := tool.Spec()
	if spec.Type != "namespace" || spec.Name != "image_gen" || len(spec.Tools) != 1 || spec.Tools[0].Name != "imagegen" || !tools.IsImageGen("image_gen", "imagegen") {
		t.Fatalf("%+v", spec)
	}
	fn := spec.Tools[0]
	if fn.Strict || !strings.Contains(fn.Description, "the user pays for every call") {
		t.Errorf("%+v", fn)
	}
	var schema struct {
		Properties map[string]struct{ Type any }
		Required   []string
	}
	if err := json.Unmarshal(fn.Parameters, &schema); err != nil || len(schema.Properties) != 4 || len(schema.Required) != 1 {
		t.Errorf("%s, %v", fn.Parameters, err)
	}
	reg, err := tools.NewRegistry(tool)
	if err != nil {
		t.Fatal(err)
	}
	call := codexapi.Item{Type: "function_call", Namespace: "image_gen", Name: "imagegen"}
	if !reg.Parallel(call.QualifiedName()) || !reg.FinishesOnCancel(call.QualifiedName()) {
		t.Error("not at once, or not finished")
	}
	if _, err := runTool(t, tool, tools.Turn{}, call); err == nil || err.Error() != "there is no image generation in this session" {
		t.Error(err)
	}
}
