package main

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

func imageCall(id, args string) codexapi.Item {
	it := modeltest.Call(id, "imagegen", args)
	it.Namespace = "image_gen"
	return it
}

// drawingHome is a home whose provider is s, as the config's extra says it.
func drawingHome(t *testing.T, s *apitest.Server, extra string) string {
	t.Helper()
	home := configHome(t, "model = \"gpt-6-luna\"\nmodel_provider = \"gw\"\n[features]\nimage_generation = true\n[tools.image_gen]\nquality = \"low\"\nsize = \"1024x640\"\n"+
		"[model_providers.gw]\nname = \"Gateway\"\nbase_url = \""+s.URL()+"\"\nenv_key = \"GW_KEY\"\n"+extra, "")
	t.Setenv("GW_KEY", "test-key")
	// The paths kcodex tells are whole, links followed; on macOS the
	// directory for temporary files is behind one (/var).
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// TestExecImageGen: exec has a picture made at the provider that asks the
// model too, with its key, and keeps it in its home, not where the user
// works; the user reads where it is and what it cost. The session is
// resumed with a screenshot, and there "the last image" is refused, for
// each has a path; by the path it is the mug that is changed. Lesson 69.
func TestExecImageGen(t *testing.T) {
	white, blue := apitest.Picture(64, 40, color.White), apitest.Picture(64, 40, color.RGBA{B: 200, A: 255})
	shot := apitest.Picture(100, 50, color.Black)
	var made string // the first picture's path: the model reads it
	s := apitest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		switch n {
		case 1:
			return modeltest.Calls(imageCall("call_1", `{"prompt":"a white\nmug"}`))
		case 3:
			return modeltest.Calls(imageCall("call_2", `{"prompt":"make it blue","num_last_images_to_include":1}`))
		case 4:
			made = regexp.MustCompile(`2\. "(.*)", made by`).FindStringSubmatch(p.Input[len(p.Input)-1].Output)[1]
			return modeltest.Calls(imageCall("call_3", fmt.Sprintf(`{"prompt":"make it blue","referenced_image_paths":[%q]}`, made)))
		}
		return modeltest.Answer("好了。")
	})
	s.ServeImages(func(n int, _ codexapi.ImageRequest) apitest.ImageReply {
		return apitest.ImageReply{Image: [][]byte{white, blue}[n-1], Usage: codexapi.ImageUsage{InputTokens: 32, OutputTokens: 1450}}
	})
	home := drawingHome(t, s, "supports_image_generation = true\n")
	work := t.TempDir()
	t.Chdir(work)
	if err := os.WriteFile(filepath.Join(work, "settings.png"), shot, 0o600); err != nil {
		t.Fatal(err)
	}

	_, first := execOut(t, "exec", "画一只白色的杯子")
	_, after := execOut(t, "exec", "resume", "-last", "-i", "settings.png", "把杯子换成蓝色")
	files, err := filepath.Glob(filepath.Join(home, "generated_images", "*", "*.png"))
	if err != nil || len(files) != 2 || filepath.Base(files[0]) != "call_1.png" || filepath.Base(files[1]) != "call_3.png" || files[0] != made {
		t.Fatalf("%q, %v; the model read %q", files, err, made)
	}
	if left, err := os.ReadDir(work); err != nil || len(left) != 1 {
		t.Errorf("in the working directory: %v, %v", left, err)
	}
	for _, want := range []string{"view_image, image_gen.imagegen\n", "\nimage generation: gpt-image-2.6-sunburst, quality low, size 1024x640, up to 10 a turn\n",
		"\ndrawing, which takes a minute or two: a white mug\n succeeded in ", "s:\nsaved to " + files[0] + "\n1024x640, low, image tokens: 32 in, 1,450 out\nkcodex\n好了。\n"} {
		if !strings.Contains(first, want) {
			t.Errorf("stderr is missing %q:\n%s", want, first)
		}
	}
	for _, want := range []string{"\ndrawing, which takes a minute or two: make it blue (from the last image)\n failed in ", "\ndrawing, which takes a minute or two: make it blue (from " + files[0] + ")\n succeeded in ",
		"s:\nsaved to " + files[1] + "\nmade from \"" + files[0] + "\"\n"} {
		if !strings.Contains(after, want) {
			t.Errorf("stderr is missing %q:\n%s", want, after)
		}
	}
	got := s.Drawn()
	if len(got) != 2 || got[0].Header.Get("Authorization") != "Bearer test-key" || got[0].Quality != "low" || len(got[1].Images) != 1 || got[1].Images[0].ImageURL != images.FileURL(white) {
		t.Errorf("%d requests for a picture", len(got))
	}
}

// TestExecImageGenLost: a picture that may have been made, and paid for,
// is asked for once, and the user reads all of that: a model may leave it out.
func TestExecImageGenLost(t *testing.T) {
	s := apitest.New(t, modeltest.Calls(imageCall("call_1", `{"prompt":"a white mug"}`)), modeltest.Answer("没画成。"))
	s.ServeImages(func(int, codexapi.ImageRequest) apitest.ImageReply { return apitest.ImageReply{HangUp: true} })
	drawingHome(t, s, "supports_image_generation = true\n")
	workDir(t)
	_, stderr := execOut(t, "exec", "画一只白色的杯子")
	const want = ": EOF. The server may have made it all the same, and the user may be billed for it. Do not call again on your own: tell the user, and let them decide\nkcodex\n没画成。\n"
	if !strings.Contains(stderr, "\nerror: no image came: ") || !strings.Contains(stderr, want) || len(s.Drawn()) != 1 {
		t.Errorf("%d requests, stderr:\n%s", len(s.Drawn()), stderr)
	}
}

// TestExecImageGenOff: without the feature there is no such tool, and
// nothing is said; with it, and a provider that makes no pictures, the
// user hears that there is none.
func TestExecImageGenOff(t *testing.T) {
	const warning = "kcodex: warning: the feature image_generation is ignored: provider gw has no image generation (supports_image_generation)\n"
	for _, tt := range []struct {
		name, extra string
		args        []string
		tool, warn  bool
	}{
		{"on", "supports_image_generation = true\n", nil, true, false},
		{"off", "supports_image_generation = true\n", []string{"-disable", "image_generation"}, false, false},
		{"a provider without", "", nil, false, true},
		{"a provider without, off", "", []string{"-disable", "image_generation"}, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := apitest.New(t, modeltest.Answer("在。"))
			drawingHome(t, s, tt.extra)
			workDir(t)
			_, on := execOut(t, append(append([]string{"exec"}, tt.args...), "在吗")...)
			if strings.Contains(on, "image_gen.imagegen") != tt.tool || strings.Contains(on, "image generation: ") != tt.tool || strings.Contains(on, warning) != tt.warn {
				t.Errorf("stderr:\n%s", on)
			}
			out, _ := execOut(t, append(append([]string{"debug", "tools"}, tt.args...), "gpt-6-luna")...)
			if strings.Contains(out, "\nimage_gen.imagegen (function)\n") != tt.tool {
				t.Errorf("debug tools:\n%s", out)
			}
		})
	}
}
