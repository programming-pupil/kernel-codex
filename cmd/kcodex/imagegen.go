package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/features"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 69: image_gen.imagegen, for kcodex exec.

// picturesDir is the directory in kcodex's home with the pictures made,
// each session's in a directory of its own. Codex's, by the same name. Not
// the directory the user works in: nobody has said yet that the picture
// belongs there.
const picturesDir = "generated_images"

// giveImageGen gives ac the tool imagegen, if the feature image_generation
// is on and the provider prov, called id, makes pictures: at its address,
// with its key, by the client that asks the model. Pictures to be changed
// are read as view_image reads them: below root, or, with shell, anywhere.
// The string, if not "", is for the user: they turned it on, and there is
// none.
func giveImageGen(ac *kc.Config, cfg config.Values, id string, prov provider.Info, root *os.Root, h hands) string {
	if !features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.ImageGeneration) {
		return ""
	}
	client := clientOf(ac.Model)
	if !prov.SupportsImageGeneration || client == nil {
		return fmt.Sprintf("the feature image_generation is ignored: provider %s has no image generation (supports_image_generation)", id)
	}
	if h.shell && !h.asks {
		root = nil
	}
	ac.Tools = append(slices.Clip(ac.Tools), kc.ImageGen(root))
	ac.Drawer, ac.ImageGen = client, cfg.ImageGen()
	return ""
}

// imageGenHeader says for the header who draws, how well, and how many
// pictures in a turn at most, if the model has the tool among ts: the user
// pays for each.
func imageGenHeader(ts []codexapi.Tool, how kc.ImageGenConfig) string {
	for _, t := range ts {
		if t.Type == "namespace" && slices.ContainsFunc(t.Tools, func(fn codexapi.Tool) bool { return tools.IsImageGen(t.Name, fn.Name) }) {
			r := how.Request("", false)
			return fmt.Sprintf("%s, quality %s, size %s, up to %d a turn", r.Model, r.Quality, r.Size, how.Most())
		}
	}
	return ""
}

// drawingCall says what a call of imagegen asks for; false for a call of
// another tool, or one that cannot be read. How long it takes is said here,
// where the user starts to wait.
func drawingCall(c codexapi.Item) (string, bool) {
	var args tools.ImageGenArgs
	if !tools.IsImageGen(c.Namespace, c.Name) || json.Unmarshal([]byte(c.Arguments), &args) != nil {
		return "", false
	}
	what := strings.Join(strings.Fields(harmless(args.Prompt)), " ")
	switch {
	case len(args.Paths) > 0:
		what += " (from " + harmless(strings.Join(args.Paths, ", ")) + ")"
	case args.Last == 1:
		what += " (from the last image)"
	case args.Last > 1:
		what += fmt.Sprintf(" (from the last %d images)", args.Last)
	}
	return what, true
}

// drawn is what the user reads of a picture that was made: where it is,
// what it was made from, and what it cost. What the model reads of it is
// for the model.
func drawn(ev engine.ImageDrawn) string {
	var b strings.Builder
	if ev.Path != "" {
		fmt.Fprintf(&b, "saved to %s", ev.Path)
	} else {
		fmt.Fprintf(&b, "not saved: %v", ev.NotSaved)
	}
	if len(ev.From) > 0 {
		fmt.Fprintf(&b, "\nmade from %s", harmless(strings.Join(ev.From, " and ")))
	}
	var how []string
	for _, s := range []string{ev.Size, ev.Quality} {
		if s != "" {
			how = append(how, s)
		}
	}
	how = append(how, fmt.Sprintf("image tokens: %s in, %s out", thousands(ev.Usage.InputTokens), thousands(ev.Usage.OutputTokens)))
	return b.String() + "\n" + strings.Join(how, ", ")
}
