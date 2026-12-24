package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 69: a picture the session has made, for a call of imagegen. It is
// a request of its own, like a search, and unlike one it takes a minute,
// and costs money each time it is sent. Most of what follows is about the
// money: when to send it again, and what to say when nobody knows whether
// there is a picture.

// Drawer makes pictures. *codexapi.Client is one.
type Drawer interface {
	DrawImage(ctx context.Context, req codexapi.ImageRequest) (*codexapi.ImageReply, error)
}

const (
	// drawTimeout is how long one call may take, what is sent again and
	// all. OpenAI: "Complex prompts may take up to 2 minutes to process."
	// Codex has no limit: a connection that says nothing more is waited for
	// until the user stops the turn.
	drawTimeout = 5 * time.Minute
	// drawRetries is how many times a picture is asked for again, where it
	// is certain that there is none.
	drawRetries = 2
)

// turnDrawing is the image generation of one turn.
type turnDrawing struct {
	server Drawer
	how    imagegen.Config
	id     string // the session's
	header http.Header
	emit   func(engine.Event)
	// shown are the pictures of the conversation: taken as a request for
	// the model goes out, before the reply that calls, as turnSearch's tail
	// is. They are the ones the model has seen when it says "the last 2",
	// whatever comes in while it draws.
	shown atomic.Pointer[[]tools.Picture]
	sent  atomic.Int64 // requests so far
}

// newDrawing is the turn's image generation, nil if it has none.
func (tc *turnContext) newDrawing(meta *model.Metadata) *turnDrawing {
	if !tc.cfg.draws(tc.noImages) {
		return nil
	}
	h := http.Header{}
	h.Set(codexapi.TurnMetadataHeader, meta.TurnMetadata())
	return &turnDrawing{server: tc.cfg.Drawer, how: tc.cfg.ImageGen, id: tc.sessionID, header: h,
		emit: func(ev engine.Event) { tc.emit(TurnEvent{ev}) }}
}

// draws says whether a turn may have pictures made whose model takes no
// pictures from a tool for the reason noImages; "": it does. One that
// cannot see what was made cannot say whether it is what the user wanted.
func (c *Config) draws(noImages string) bool {
	return c.Drawer != nil && noImages == ""
}

// withDrawing is ts, the caller's own, without imagegen, if a turn on m
// cannot have pictures made. A call to it is answered all the same: the
// history may hold some, from before the model was switched. Lesson 69.
func (c *Config) withDrawing(ts []codexapi.Tool, m models.Info) []codexapi.Tool {
	if _, why := c.toolImages(m); c.draws(why) {
		return ts
	}
	for i, t := range ts {
		if t.Type == "namespace" && t.Name == tools.ImageGenNamespace {
			ts[i].Tools = slices.DeleteFunc(slices.Clone(t.Tools), func(fn codexapi.Tool) bool { return tools.IsImageGen(t.Name, fn.Name) })
		}
	}
	return slices.DeleteFunc(ts, func(t codexapi.Tool) bool { return t.Type == "namespace" && len(t.Tools) == 0 })
}

// asked notes what the turn asks the model with.
func (d *turnDrawing) asked(input []codexapi.Item) {
	ps := shownPictures(input)
	d.shown.Store(&ps)
}

// pictures are tools.Turn's Shown.
func (d *turnDrawing) pictures() []tools.Picture {
	if ps := d.shown.Load(); ps != nil {
		return *ps
	}
	return nil
}

// draw has the picture w made, for the call callID, and saves it.
//
// Once the picture has come, nothing stops it any more: it is paid for. A
// turn stopped while it is being written has it, in the file and in the
// history. And one that could not be saved is not lost: the model gets it.
func (d *turnDrawing) draw(ctx context.Context, callID string, w tools.Drawing) (tools.Drawn, error) {
	req := d.how.Request(w.Prompt, w.Transparent)
	req.Header = d.header
	ev := engine.ImageDrawn{CallID: callID}
	for _, p := range w.From {
		req.Images = append(req.Images, codexapi.ImageSource{ImageURL: p.URL})
		ev.From = append(ev.From, p.String())
	}
	limited, cancel := context.WithTimeout(ctx, drawTimeout)
	defer cancel()
	reply, err := d.ask(limited, req)
	if err != nil {
		return tools.Drawn{}, drawError(err, ctx.Err() != nil, limited.Err() != nil)
	}
	path, err := d.how.Save(d.id, callID, reply.Image)
	ev.Path, ev.NotSaved, ev.Quality, ev.Size, ev.Usage = path, err, reply.Quality, reply.Size, reply.Usage
	d.emit(ev)
	return tools.Drawn{Image: reply.Image, Path: path, NotSaved: err}, nil
}

// errMost is a turn that has asked for as many pictures as it may.
var errMost = errors.New("this turn has asked for as many images as it may")

// ask sends req, and sends it again only where the server cannot have made
// a picture: it was never reached, or it said that it failed. (Codex sends
// any request again whose connection broke, up to 4 times. Issue 45381 is
// what that looks like: minutes, and then "network error". Each of them may
// have made a picture.)
func (d *turnDrawing) ask(ctx context.Context, req codexapi.ImageRequest) (*codexapi.ImageReply, error) {
	last := errMost // the error to give if there is no request to give one
	for n := 1; ; n++ {
		if d.sent.Add(1) > int64(d.how.Most()) {
			return nil, last
		}
		reply, err := d.server.DrawImage(ctx, req)
		if err == nil && imagegen.Extension(reply.Image) == "" {
			return nil, errors.New("what the server sent is not an image")
		}
		if err == nil || n > drawRetries || !surelyNone(err) {
			return reply, err
		}
		last = err
		v := model.Classify(err)
		if v.Retry == model.Fatal {
			return nil, err
		}
		wait := engine.Backoff(n)
		if !v.At.IsZero() {
			wait = time.Until(v.At) // the server's word
		}
		if by, ok := ctx.Deadline(); ok && time.Until(by) < wait {
			return nil, err // there is no time for another
		}
		select {
		case <-ctx.Done():
			return nil, err // the last one failed: that is known
		case <-time.After(wait):
		}
	}
}

// surelyNone says whether err means that no picture was made. The status
// has to be the API's own word: a 502 or a 504 is that of a server on the
// way, which has lost sight of the one that draws.
func surelyNone(err error) bool {
	if codexapi.NeverSent(err) || httpclient.Untrusted(err) {
		return true
	}
	var ae *codexapi.APIError
	return errors.As(err, &ae) && !slices.Contains([]int{http.StatusRequestTimeout, http.StatusBadGateway, http.StatusGatewayTimeout}, ae.StatusCode)
}

// drawError is err as the model reads it: what happened, whether there may
// be a picture all the same, and what to do now. The last is never left
// out. A model that reads only "failed" may well try again, and here each
// try is money; and only the user knows what a picture is worth to them.
func drawError(err error, stopped, late bool) error {
	var ae *codexapi.APIError
	errors.As(err, &ae)
	switch {
	case errors.Is(err, errMost):
		return fmt.Errorf("no image was made: %w. Tell the user: they can ask for more in their next message", err)
	case !surelyNone(err):
		const perhaps = "The server may have made it all the same, and the user may be billed for it. "
		if stopped {
			return errors.New("the user stopped the turn before the image came. " + perhaps + "Do not call again unless they ask for it")
		}
		why := fmt.Sprintf("no image came: %s. ", shortError(err))
		if late {
			why = fmt.Sprintf("no image came within %v, and nothing says why. ", drawTimeout)
		}
		return errors.New(why + perhaps + "Do not call again on your own: tell the user, and let them decide")
	case ae != nil && (ae.Code == "moderation_blocked" || ae.Type == "image_generation_user_error"):
		return fmt.Errorf("no image was made: %s\nThe server refuses this image. Do not ask for it again, nor in other words: tell the user what was refused", shortError(err))
	case ae != nil && (slices.Contains([]int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound}, ae.StatusCode) ||
		ae.StatusCode == http.StatusTooManyRequests && spent(*ae)):
		return fmt.Errorf("no image was made: %s\nEvery call will fail this way: do not try again, and tell the user", shortError(err))
	case ae != nil && ae.StatusCode < 500 && ae.StatusCode != http.StatusTooManyRequests:
		return fmt.Errorf("no image was made: %s\nDo not send the same again", shortError(err))
	}
	return fmt.Errorf("no image was made: %s\nDo not call again on your own: tell the user", shortError(err))
}

// spent says whether e, a 429, is about money and not about haste: also if
// the server had said when to come back, it would be no use.
func spent(e codexapi.APIError) bool {
	e.RetryAt = time.Now()
	return model.Classify(&e).Retry == model.Fatal
}

// shownPictures are the pictures in items, oldest first, each with where
// the model was told its file is. Nothing else notes them: a session that
// is resumed, forked or rolled back has the ones its history has. Codex's
// recent_images (ext/image-generation/src/tool.rs), which has no paths.
func shownPictures(items []codexapi.Item) []tools.Picture {
	var ps []tools.Picture
	calls := map[string]codexapi.Item{}
	for _, it := range items {
		if it.CallID != "" && !it.IsToolOutput() {
			calls[it.CallID] = it
		}
		for i, p := range it.Content {
			if p.Type != "input_image" {
				continue
			}
			pic := tools.Picture{URL: p.ImageURL}
			if it.Role == "user" {
				pic.By = "the user sent"
			}
			if i > 0 {
				pic.Path = userinput.LabelPath(it.Content[i-1])
			}
			ps = append(ps, pic)
		}
		for _, p := range it.OutputParts {
			if p.Type == "input_image" {
				ps = append(ps, fromTool(p.ImageURL, calls[it.CallID], it.OutputParts))
			}
		}
	}
	return ps
}

// fromTool is a picture in the result parts of call.
func fromTool(url string, call codexapi.Item, parts []codexapi.ContentPart) tools.Picture {
	pic := tools.Picture{URL: url, By: "from " + cmp.Or(call.QualifiedName(), "a tool")}
	switch {
	case tools.IsImageGen(call.Namespace, call.Name):
		pic.By = "made by " + call.QualifiedName()
		for _, p := range parts {
			pic.Path = cmp.Or(pic.Path, tools.SavedPath(p.Text))
		}
	case call.Namespace == "" && call.Name == "view_image":
		var args struct{ Path string }
		if json.Unmarshal([]byte(call.Arguments), &args) == nil {
			pic.Path = args.Path
		}
	}
	return pic
}
