package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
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

// noImages is why model m takes no pictures, as the model is told; "" if
// it does. It does if its catalog entry says so; one without an entry is
// taken to, as Codex takes one it does not know.
func (c *Config) noImages(m models.Info) string {
	if c.Lookup != nil && !m.TakesImages() {
		return "you do not support image inputs"
	}
	return ""
}

// toolImages is how big the pictures in tools' results may be in a turn
// of c on model m; or, with no Budget, why there may be none, as the
// model is told.
func (c *Config) toolImages(m models.Info) (b images.Budget, refused string) {
	if why := c.noImages(m); why != "" {
		return images.Budget{}, why
	}
	if caps := model.CapabilitiesOf(c.Engine.Model); !caps.ToolImages {
		return images.Budget{}, fmt.Sprintf("the %s API takes no images in the result of a tool", caps.API)
	}
	return c.pictureBudget(m), ""
}

// pictureBudget is how big a picture model m takes, wherever it comes
// from: big if its entry says so; a model asked in Responses Lite's way
// always does, for Lite has no detail to ask for less with (Codex's
// unified_image_budget).
func (c *Config) pictureBudget(m models.Info) images.Budget {
	if m.SupportsImageDetailOriginal || m.UseResponsesLite {
		return images.Original
	}
	return images.High
}

// readyImages returns items with the pictures in them ready to be sent,
// those in the results of tools and, since Lesson 60, in the user's
// messages: each is one the server can read, no bigger than b.
// One that was made smaller is followed by a line that says so: a model
// that points at something in the picture, or cuts a piece out of the
// file, has to know the scale. (Codex says it in a message of its own,
// with the feature image_resize_notice, off by default.) One that cannot
// be sent becomes a line that says why. items stay as they are: the tool's
// caller has them too.
//
// Whether the turn's model takes pictures at all makes no difference here:
// the next one may. The history keeps what there is, and what is sent goes
// by the model (picturesView, Lesson 60). Till then a picture in a tool's
// result was dropped here for a model that takes none.
func readyImages(items []codexapi.Item, b images.Budget) []codexapi.Item {
	items = slices.Clone(items)
	for i := range items {
		it := &items[i]
		it.Content, it.Notes = readyNoted(it.Content, it.Notes, b)
		it.OutputParts = readyParts(it.OutputParts, b)
	}
	return items
}

// readyParts is readyImages for the parts of one item.
func readyParts(in []codexapi.ContentPart, b images.Budget) []codexapi.ContentPart {
	out, _ := readyNoted(in, nil, b)
	return out
}

// readyNoted is readyParts for parts that have notes: a line kcodex adds has
// one of its own, or every note after it would be the next part's. Lesson 87.
func readyNoted(in []codexapi.ContentPart, notes []codexapi.Note, b images.Budget) ([]codexapi.ContentPart, []codexapi.Note) {
	if !hasImage(in) {
		return in, notes
	}
	noted := len(notes) == len(in)
	var out []codexapi.ContentPart
	var outNotes []codexapi.Note
	for i, p := range in {
		parts := []codexapi.ContentPart{p}
		if p.Type == "input_image" {
			parts = readyImage(p.ImageURL, b)
		}
		out = append(out, parts...)
		for _, q := range parts {
			switch {
			case !noted:
			case q.Type == p.Type:
				outNotes = append(outNotes, notes[i])
			case len(parts) == 1:
				outNotes = append(outNotes, imageNote(fragment.ImageOmitted))
			default:
				outNotes = append(outNotes, imageNote(fragment.ImageResized))
			}
		}
	}
	if !noted {
		outNotes = notes
	}
	return out, outNotes
}

func imageNote(kind string) codexapi.Note {
	return codexapi.Note{Kind: kind, By: codexapi.Author{Type: codexapi.ByHarness}}
}

func hasImage(parts []codexapi.ContentPart) bool {
	return codexapi.Result{Parts: parts}.HasImage()
}

// resizedFrom starts the line after a picture that was made smaller.
const resizedFrom = "The image was resized from "

func readyImage(url string, b images.Budget) []codexapi.ContentPart {
	omitted := func(why string) []codexapi.ContentPart { return []codexapi.ContentPart{omitted(why)} }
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
		parts = append(parts, codexapi.TextPart(fmt.Sprintf(resizedFrom+"%dx%d to %dx%d pixels.",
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
	for _, parts := range []*[]codexapi.ContentPart{&it.Content, &it.OutputParts} {
		if !hasImage(*parts) {
			continue
		}
		*parts = slices.Clone(*parts)
		for i, p := range *parts {
			if p.Type != "input_image" {
				continue
			}
			if w, h, ok := images.Size(p.ImageURL); ok {
				pictures += images.Tokens(w, h)
			} else {
				pictures += int64(images.High.MaxPatches) * 6 / 5
			}
			(*parts)[i].ImageURL = ""
		}
	}
	b, _ := json.Marshal(it)
	return pictures + int64(len(b)+3)/4
}
