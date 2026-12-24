package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 59: a tool hands over a picture as it has it, and the session
// makes it one that can be sent, in one place, as it goes into the
// history. It has to be then and not later. An item of the history goes
// with every request that follows: a picture the server cannot read fails
// not one request but each one from there on, and one made smaller at
// each request would have to come out the same to the last byte, or the
// server's cache of what precedes it is lost. Codex does it there too
// (prepare_conversation_items_for_history in core/src/session/mod.rs).
//
// It takes a moment, a second for a big picture, in which the turn's
// goroutine does nothing else. images.Prepare keeps its last answers: a
// tool that asked it first, in its call's own goroutine, as view_image
// does, has the turn wait for nothing.

// toolImages is how big the pictures in tools' results may be in a turn
// of c on model m; or, with no Budget, why there may be none, as the
// model is told.
//
// A model takes pictures if its catalog entry says so; one without an
// entry is taken to, as Codex takes one it does not know. It takes them
// big if the entry says that too; a model asked in Responses Lite's way
// always does, for Lite has no detail to ask for less with (Codex's
// unified_image_budget).
func (c *Config) toolImages(m models.Info) (b images.Budget, refused string) {
	switch caps := model.CapabilitiesOf(c.Engine.Model); {
	case c.Lookup != nil && !slices.Contains(m.InputModalities, "image"):
		return images.Budget{}, "you do not support image inputs"
	case !caps.ToolImages:
		return images.Budget{}, fmt.Sprintf("the %s API takes no images in the result of a tool", caps.API)
	}
	return c.pictureBudget(m), ""
}

// pictureBudget is how big a picture model m takes, wherever it comes
// from.
func (c *Config) pictureBudget(m models.Info) images.Budget {
	if m.SupportsImageDetailOriginal || m.UseResponsesLite {
		return images.Original
	}
	return images.High
}

// readyImages returns items with the pictures in the results of tools
// ready to be sent: each is one the server can read, no bigger than b.
// One that was made smaller is followed by a line that says so: a model
// that points at something in the picture, or cuts a piece out of the
// file, has to know the scale. (Codex says it in a message of its own,
// with the feature image_resize_notice, off by default.) One that cannot
// be sent becomes a line that says why. items stay as they are: the tool's
// caller has them too.
func readyImages(items []codexapi.Item, b images.Budget, refused string) []codexapi.Item {
	for i, it := range items {
		if !it.Result().HasImage() {
			continue
		}
		items = slices.Clone(items)
		var parts []codexapi.ContentPart
		for _, p := range it.OutputParts {
			if p.Type != "input_image" {
				parts = append(parts, p)
				continue
			}
			parts = append(parts, readyImage(p.ImageURL, b, refused)...)
		}
		items[i].OutputParts = parts
	}
	return items
}

func readyImage(url string, b images.Budget, refused string) []codexapi.ContentPart {
	omitted := func(why string) []codexapi.ContentPart {
		return []codexapi.ContentPart{codexapi.TextPart("image content omitted because " + why)}
	}
	if b == (images.Budget{}) {
		return omitted(refused)
	}
	if !strings.HasPrefix(url, "data:") {
		return omitted("remote image URLs are not supported")
	}
	file, err := images.FromDataURL(url)
	if err != nil {
		return omitted("it could not be processed: " + err.Error())
	}
	p, err := images.Prepare(file, b)
	if err != nil {
		return omitted("it could not be processed: " + err.Error())
	}
	parts := []codexapi.ContentPart{codexapi.ImagePart(images.DataURL(p.MIME, p.Bytes))}
	if p.Resized() {
		parts = append(parts, codexapi.TextPart(fmt.Sprintf("The image was resized from %dx%d to %dx%d pixels.",
			p.SourceWidth, p.SourceHeight, p.Width, p.Height)))
	}
	return parts
}

// itemTokens is about how many tokens item it takes: a token for every 4
// bytes of its JSON, as Codex guesses, but for the pictures in it. Those
// are not billed by the byte: the base64 of a screenshot of 1 MB would
// count for over 300,000 tokens, where the server counts some 7,000. They
// count by their size in pixels (images.Tokens); one whose size cannot be told,
// for as much as most models let a picture take.
func itemTokens(it codexapi.Item) int64 {
	var pictures int64
	if it.Result().HasImage() {
		it.OutputParts = slices.Clone(it.OutputParts)
		for i, p := range it.OutputParts {
			if p.Type != "input_image" {
				continue
			}
			if w, h, ok := images.Size(p.ImageURL); ok {
				pictures += images.Tokens(w, h)
			} else {
				pictures += int64(images.High.MaxPatches) * 6 / 5
			}
			it.OutputParts[i].ImageURL = ""
		}
	}
	b, _ := json.Marshal(it)
	return pictures + int64(len(b)+3)/4
}
