package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/images"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
)

// Lesson 60: kcodex exec -i FILE attaches a picture to the prompt, as
// codex exec -i does. One -i, one file: Codex's takes several values
// ("-i a.png b.png"), and a prompt right after them goes for one more
// picture; it also splits a value at each comma, and a file with a comma
// in its name cannot be given. Go's flag package does neither.

// imageFlags is -i FILE, any number of times.
type imageFlags []string

func (f *imageFlags) String() string     { return strings.Join(*f, " ") }
func (f *imageFlags) Set(s string) error { *f = append(*f, s); return nil }

// attach reads the pictures of -i, and checks them: before anything is
// sent, or written down. b is how big they may be.
func attach(files []string, b images.Budget) (kc.Input, error) {
	var in kc.Input
	for _, f := range files {
		in = append(in, kc.InputFile(f))
	}
	in, err := in.Load(b)
	if err != nil {
		return nil, fmt.Errorf("-i: %w", err)
	}
	return in, nil
}

// seenFrom is the pictures of in with their paths as the model is to read
// them in a turn that runs in another folder than kcodex does: in full.
func seenFrom(in kc.Input) (kc.Input, error) {
	for i := range in {
		path, err := filepath.Abs(in[i].Path)
		if err != nil {
			return nil, err
		}
		in[i].Path = path
	}
	return in, nil
}

// attached is the line of the header for each picture of in: "[image:
// chart.png: PNG, 320x192, 6.0 KB]".
func attached(in kc.Input) []string {
	var out []string
	for _, p := range in {
		out = append(out, fmt.Sprintf("[image: %s: %s]", p.Path, images.Describe(images.FileURL(p.Image))))
	}
	return out
}
