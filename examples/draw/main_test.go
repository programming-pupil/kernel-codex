package main

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestDraw: the mug is painted, saved, and painted again from its file, in
// blue and nothing else changed.
func TestDraw(t *testing.T) {
	call := func(id, args string) modeltest.Reply {
		it := modeltest.Call(id, "imagegen", args)
		it.Namespace = "image_gen"
		return modeltest.Calls(it)
	}
	dir := t.TempDir()
	path := func(name string) string {
		found, _ := filepath.Glob(filepath.Join(dir, "*", name))
		return strings.Join(found, " ")
	}
	m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		switch n {
		case 1:
			return call("c1", `{"prompt":"a white mug on a wooden table"}`)
		case 3:
			return call("c2", fmt.Sprintf(`{"prompt":"make the white mug blue","referenced_image_paths":[%q]}`, path("c1.png")))
		}
		return modeltest.Answer("好了。")
	})
	var out bytes.Buffer
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  painter: 0 image(s) in, ", "  saved: " + path("c1.png") + "\n", "  painter: 1 image(s) in, ",
		fmt.Sprintf("  saved: %s, made from %q\n", path("c2.png"), path("c1.png"))} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	at := func(name string, x, y int) color.RGBA {
		f, err := os.Open(path(name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		m, err := png.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		return color.RGBAModel.Convert(m.At(x, y)).(color.RGBA)
	}
	if a, b := at("c1.png", 150, 100), at("c2.png", 150, 100); a != colors["white"] || b != colors["blue"] {
		t.Errorf("the mug is %v, then %v", a, b)
	}
	if a, b := at("c1.png", 10, 180), at("c2.png", 10, 180); a != b {
		t.Errorf("the table is %v, then %v", a, b)
	}
}
