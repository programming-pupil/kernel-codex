package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// grayPNG writes a PNG of 64 by 48 pixels at path, and returns it.
func grayPNG(t *testing.T, path string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 64, 48))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestExecViewImage: the model gets the picture, whoever watches gets
// what it is, and nobody the base64. Lesson 59.
func TestExecViewImage(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "view_image", `{"path":"a.png"}`)),
		modeltest.Calls(modeltest.Call("call_2", "view_image", `{"path":"go.mod"}`)),
		modeltest.Answer("一片灰。"))
	useModel(t, m)
	workDir(t)
	file := grayPNG(t, "a.png")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "a.png 里是什么"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	_, got, _ := strings.Cut(stderr.String(), "a.png 里是什么\n") // after the prompt
	got = regexp.MustCompile(` in \d+ms:`).ReplaceAllString(got, " in Nms:")
	want := fmt.Sprintf(`tool
view_image {"path":"a.png"}
 succeeded in Nms:
[image: PNG, 64x48, %d bytes]
tool
view_image {"path":"go.mod"}
 failed in Nms:
error: unable to process image: its content is not an image but text/plain
`, len(file))
	if !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s\nwant it to start with:\n%s", got, want)
	}
	in := m.Prompts()[1].Input
	if parts := in[len(in)-1].OutputParts; len(parts) != 1 || parts[0].ImageURL != images.DataURL("image/png", file) {
		t.Errorf("the model gets %.200v", parts)
	}
}

// TestExecViewImageReach: with no shell the model sees pictures in the
// working directory only; with one, anywhere, as its commands do; and
// with the feature off there is no such tool.
func TestExecViewImageReach(t *testing.T) {
	workDir(t)
	outside := filepath.Join(t.TempDir(), "b.png")
	grayPNG(t, outside)
	args, _ := json.Marshal(map[string]string{"path": outside})
	for _, tt := range []struct {
		flags []string
		has   bool
		want  string
	}{
		{nil, true, "error: unable to locate image at `" + outside + "`: path escapes from parent"},
		{[]string{"-yolo"}, true, "[image]"},
		{[]string{"-yolo", "-disable", "view_image"}, false, "error: unknown tool view_image"},
		{[]string{"-c", "features.view_image=false"}, false, "error: unknown tool view_image"},
	} {
		m := modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "view_image", string(args))), modeltest.Answer("好。"))
		useModel(t, m)
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"exec"}, tt.flags...), "看看"), &stdout, &stderr); code != 0 {
			t.Fatalf("%v: exit code = %d, stderr: %s", tt.flags, code, stderr.String())
		}
		var names []string
		for _, tool := range m.Prompts()[0].Tools {
			names = append(names, tool.Name)
		}
		if got := slices.Contains(names, "view_image"); got != tt.has {
			t.Errorf("%v: the model gets %v", tt.flags, names)
		}
		in := m.Prompts()[1].Input
		if got := in[len(in)-1].Result().String(); got != tt.want {
			t.Errorf("%v: %q, want %q", tt.flags, got, tt.want)
		}
	}
}

// TestDescribeImageResult: debug call and its like say what a picture in
// a result is, in the line that counts the bytes of its text.
func TestDescribeImageResult(t *testing.T) {
	file := grayPNG(t, filepath.Join(t.TempDir(), "a.png"))
	it := codexapi.ToolResult(codexapi.Item{CallID: "call_1"}, codexapi.Result{Parts: []codexapi.ContentPart{
		codexapi.TextPart("seven"), codexapi.ImagePart(images.FileURL(file))}})
	want := fmt.Sprintf("5 bytes, PNG, 64x48, %d bytes", len(file))
	if got := resultSize(it); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// TestViewImageSaysWhatItIs: as TestToolsSayWhatTheyAre, for the tool the
// feature gives.
func TestViewImageSaysWhatItIs(t *testing.T) {
	spec := tools.ViewImage(nil).Spec()
	if spec.Description == "" || strings.Contains(strings.Join(parametersOf(spec.Parameters), "\n"), "(says nothing of itself)") {
		t.Errorf("%+v", spec)
	}
}
