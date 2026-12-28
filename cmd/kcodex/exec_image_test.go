package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 60: kcodex exec -i.

// TestExecImage: the pictures go before the prompt, in the order of the
// -i's, a name with a comma in it whole; whoever watches sees what they
// are. The session's title is the prompt.
func TestExecImage(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("都是灰的。"))
	useModel(t, m)
	configHome(t, "", "")
	workDir(t)
	file := grayPNG(t, "a.png")
	grayPNG(t, "b,c.png")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-i", "a.png", "-image", "b,c.png", "一样吗？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := fmt.Sprintf("user\n[image: a.png: PNG, 64x48, %d bytes]\n[image: b,c.png: PNG, 64x48, %d bytes]\n一样吗？\n", len(file), len(file))
	if !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing\n%s\n%s", want, stderr.String())
	}
	in := m.Prompts()[0].Input
	var got []string
	for _, p := range in[len(in)-1].Content {
		if p.ImageURL == images.DataURL("image/png", file) {
			p.Text = "the file"
		}
		got = append(got, p.Text)
	}
	if s := strings.Join(got, "|"); s != `<image name=[Image #1] path="a.png">|the file|</image>|<image name=[Image #2] path="b,c.png">|the file|</image>|一样吗？` {
		t.Errorf("the model gets %s", s)
	}
	stdout.Reset()
	if code := run([]string{"sessions", "list"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "一样吗？") || strings.Contains(stdout.String(), "<image") {
		t.Errorf("kcodex sessions list: %d\n%s", code, stdout.String())
	}
}

// TestExecImageRefused: what cannot be shown to the model is told to the
// user, before anything is sent or written down.
func TestExecImageRefused(t *testing.T) {
	c := models.BundledCatalog()
	prompt := "你是 kcodex。" // an entry in a file has to have one (Lesson 78)
	for i := range c.Models {
		c.Models[i].InputModalities, c.Models[i].ModelMessages.InstructionsTemplate = []string{"text"}, &prompt
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	blind := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(blind, b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"no such file", []string{"-i", "none.png", "看看"}, "kcodex: -i: attach image: stat none.png: no such file or directory"},
		{"text", []string{"-i", "go.mod", "看看"}, "kcodex: -i: attach image go.mod: its content is not an image but text/plain"},
		{"no prompt to go on with", []string{"resume", "-last", "-i", "a.png"}, "kcodex: -i: a picture goes with a prompt"},
		{"no prompt for the fork", []string{"fork", "-i", "a.png", "x"}, "kcodex: -i: a picture goes with a prompt"},
		{"a model that takes none", []string{"-i", "a.png", "-m", "gpt-6-luna", "-c", "model_catalog_json=" + blind, "看看"},
			"kcodex: -i: model gpt-6-luna does not support image inputs: leave the pictures out, or switch models (-m)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			useModel(t, modeltest.New(t))
			home := configHome(t, "", "")
			workDir(t)
			grayPNG(t, "a.png")
			var stdout, stderr bytes.Buffer
			if code := run(append([]string{"exec"}, tt.args...), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("exit code = %d, stderr:\n%s\nwant 2, %q", code, stderr.String(), tt.want)
			}
			if files := sessionFiles(t, home); len(files) > 0 {
				t.Errorf("written: %q", files)
			}
		})
	}
}

// TestExecResumeImage: a session resumed from elsewhere runs where it ran:
// the model reads the path in full, one that holds there.
func TestExecResumeImage(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("灰的。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "记住这里")
	workDir(t) // elsewhere
	grayPNG(t, "a.png")
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	execRun(t, "resume", "-i", "a.png", id, "看看")
	in := m.Prompts()[1].Input
	if got, want := in[len(in)-1].Content[0].Text, fmt.Sprintf("<image name=[Image #1] path=%q>", filepath.Join(here, "a.png")); got != want {
		t.Errorf("the label is %s, want %s", got, want)
	}
}
