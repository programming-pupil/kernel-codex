package codexapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"time"
)

// Lesson 69: a picture made by another model. The Responses API has a tool
// of the server's for it; Codex had it, and took it out for one that it
// runs itself (PR 31597): a request of its own to the Images API, whose
// answer is one picture, or none.

// DefaultImageModel is the model that draws, if nobody names another. It
// is what the Images API takes for one by itself. Codex's is in its code,
// gpt-image-2, which the API shuts down on February 26, 2027.
const DefaultImageModel = "gpt-image-2.6-sunburst"

// MaxImageReply is the most bytes of an answer that are read. A picture of
// 1024x640 came in 2 MB: base64, and, as long again, what the server needs
// to go on with it.
const MaxImageReply = 64 << 20

// ImageRequest asks for one picture.
type ImageRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	// Images are the pictures to change. None: a new one is made.
	Images     []ImageSource `json:"images,omitempty"`
	Background string        `json:"background,omitempty"` // "opaque", "transparent", "auto"
	Quality    string        `json:"quality,omitempty"`    // "low" to "max", or "auto"
	Size       string        `json:"size,omitempty"`       // "1024x1024", "auto"
	// Header goes with this request alone.
	Header http.Header `json:"-"`
}

// ImageSource is a picture to change, as a data URL (images.DataURL). The
// API takes files uploaded before it too, by their id.
type ImageSource struct {
	ImageURL string `json:"image_url"`
}

// ImageReply is the picture that was made.
type ImageReply struct {
	Image []byte // the file as the server sent it: a PNG, unless asked otherwise
	// Model, Quality and Size are what was used, where the request had
	// "auto", or nothing.
	Model, Quality, Size string
	Usage                ImageUsage
}

// ImageUsage is what a picture costs, in tokens. They are not the tokens
// of the model that asked for it: the Images API has its own prices, one
// for the pictures and the words that go in, one for the picture that
// comes out.
type ImageUsage struct {
	InputTokens        int `json:"input_tokens"`
	InputTokensDetails struct {
		ImageTokens int `json:"image_tokens"` // the rest are words, and cost less. Lesson 89
	} `json:"input_tokens_details"`
	OutputTokens int `json:"output_tokens"`
}

// DrawImage has a picture made: POST the base URL's /images/generations,
// or, with pictures to change, /images/edits. Everything else is as with
// Search: the same token, to the same server, no redirect followed; a
// status other than 200 OK comes back as an *APIError. Codex's
// ImagesClient (codex-api/src/endpoint/images.rs).
//
// It asks once. An error does not say that no picture was made: see
// NeverSent.
func (c *Client) DrawImage(ctx context.Context, req ImageRequest) (*ImageReply, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out := outgoing{model: req.Model, path: "/images/generations", body: body, header: req.Header}
	if len(req.Images) > 0 {
		out.path = "/images/edits"
	}
	if c.Trace != nil {
		c.trace(out.line(), withoutBase64(body))
	}
	resp, err := c.post(ctx, out)
	if err != nil {
		return nil, err
	}
	received := time.Now()
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageReply+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxImageReply {
		return nil, fmt.Errorf("the image reply has more than %d bytes", MaxImageReply)
	}
	if c.Trace != nil {
		c.trace("← "+resp.Status, withoutBase64(data))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp, data, received)
	}
	var reply struct {
		Data []struct {
			Image string `json:"b64_json"`
		} `json:"data"`
		Model   string     `json:"model"`
		Quality string     `json:"quality"`
		Size    string     `json:"size"`
		Usage   ImageUsage `json:"usage"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, fmt.Errorf("the image reply is not what was expected (%s): %w", firstBytes(data), err)
	}
	if len(reply.Data) == 0 || reply.Data[0].Image == "" {
		return nil, errors.New("the image reply has no image")
	}
	picture, err := base64.StdEncoding.DecodeString(reply.Data[0].Image)
	if err != nil {
		return nil, fmt.Errorf("the image in the reply cannot be decoded: %w", err)
	}
	return &ImageReply{Image: picture, Model: reply.Model, Quality: reply.Quality, Size: reply.Size, Usage: reply.Usage}, nil
}

// NeverSent says whether err means that no request reached the server: no
// connection to it came about, or none to the proxy before it. Of any
// other error without a reply, a connection that broke or a time that ran
// out, nobody on this side can say what the server did. For a picture that
// makes a difference: it may be made, and paid for.
//
// No token to send it with, no WebSocket to send it over: these are from
// before the request too. Lesson 89.
func NeverSent(err error) bool {
	var op *net.OpError
	var b beforeSending
	return errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect") || errors.As(err, &b)
}

// beforeSending is an error from before the request was sent.
type beforeSending struct{ error }

func (e beforeSending) Unwrap() error { return e.error }

// base64Run is what no JSON has but base64.
var base64Run = regexp.MustCompile(`[A-Za-z0-9+/_-]{200,}={0,2}`)

// withoutBase64 is body with the pictures in it cut short, for a person to
// read: one of 1 MB is 1.3 million letters.
func withoutBase64(body []byte) []byte {
	return base64Run.ReplaceAllFunc(body, func(b []byte) []byte {
		return fmt.Appendf(nil, "%s…(%d bytes)", b[:16], len(b))
	})
}
