// Package imagegen is how kcodex has pictures made: by which model, how
// good and how big, how many at most, and where the files go. The request
// is codexapi's, the tool the model calls is tools.ImageGen; the session
// brings them together. Lesson 69.
package imagegen

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

const (
	// DefaultQuality is the quality asked for if none is set. Codex asks
	// for "auto", which leaves it to the server, and with it the price: at
	// 1024x1024 the best costs more than eight times the cheapest.
	DefaultQuality = "medium"
	// DefaultSize leaves the size to the server, which goes by the prompt:
	// what is asked for as a banner comes out wide. As Codex.
	DefaultSize = "auto"
	// DefaultMaxPerTurn is how many requests for a picture one turn may
	// send, if nothing else is set. Codex has no such limit.
	DefaultMaxPerTurn = 10
)

// Config is how pictures are made. Whether they are is up to who has the
// tool among the session's: each picture costs the user money, apart from
// what the conversation costs. The zero Config has them made at the
// defaults, and saves none.
type Config struct {
	// Model draws: codexapi.DefaultImageModel if "". Quality is one
	// of Qualities, DefaultQuality if ""; Size is "auto" or
	// the pixels, "1024x1024", DefaultSize if "". The model of the session
	// has no say in any of them, and is not told: they are the bill.
	Model, Quality, Size string
	// MaxPerTurn is how many requests a turn may send, the ones that failed
	// and the ones sent again counted; 0: DefaultMaxPerTurn. The user's
	// next message starts a new turn.
	MaxPerTurn int
	// Dir is where the files go, each session's in a directory of its own.
	// "": they are not saved, and are in the conversation only.
	Dir string
}

// Qualities are what Quality may be. The models before gpt-image-2.5 stop
// at "high": the server says so.
var Qualities = []string{"low", "medium", "high", "xhigh", "max", "auto"}

var pixels = regexp.MustCompile(`^[1-9][0-9]{1,4}x[1-9][0-9]{1,4}$`)

// Check says what is wrong with c. Which sizes there are depends on the
// model that draws: the server says so.
func (c Config) Check() error {
	switch {
	case c.Quality != "" && !slices.Contains(Qualities, c.Quality):
		return fmt.Errorf("quality %q is none of %s", c.Quality, strings.Join(Qualities, ", "))
	case c.Size != "" && c.Size != "auto" && !pixels.MatchString(c.Size):
		return fmt.Errorf(`size %q is neither "auto" nor two numbers like "1024x1024"`, c.Size)
	case c.MaxPerTurn < 0:
		return errors.New("the most pictures in a turn cannot be less than 0")
	}
	return nil
}

// Most is how many requests for a picture a turn may send.
func (c Config) Most() int { return cmp.Or(c.MaxPerTurn, DefaultMaxPerTurn) }

// Request is a request for what prompt says, made as c says. The
// background is said each time, not left to the server: the model that
// calls has decided it, and one that is not asked for is a surprise.
func (c Config) Request(prompt string, transparent bool) codexapi.ImageRequest {
	background := "opaque"
	if transparent {
		background = "transparent"
	}
	return codexapi.ImageRequest{Model: cmp.Or(c.Model, codexapi.DefaultImageModel), Prompt: prompt, Background: background,
		Quality: cmp.Or(c.Quality, DefaultQuality), Size: cmp.Or(c.Size, DefaultSize)}
}
