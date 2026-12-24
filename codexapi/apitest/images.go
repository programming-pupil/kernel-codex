package apitest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// ImageReply is one answer to a request for a picture (Lesson 69): Image,
// the file, one of Picture's if nil; or Body, sent as it is with a 200 OK,
// for a reply that is not the API's; or Err, the API's error, with its
// status.
type ImageReply struct {
	Image []byte
	Usage codexapi.ImageUsage
	Body  []byte
	Err   *codexapi.APIError
	// HangUp drops the connection instead of a reply: the client cannot
	// tell whether there is a picture now.
	HangUp bool
	// Hold, if not nil, keeps the reply back until it is closed, or the
	// request ends: a test sees what happens while a picture is made.
	Hold chan struct{}
}

// ServeImages makes the server draw: POST /images/generations and
// /images/edits next to the API (/v1/images/edits, or where At says).
// reply says how to answer the nth request, from 1. The token is checked
// as for a request for the model (Accept). A request without a model or a
// prompt gets a 400, and so does one for a change without a picture, or
// with one that is no picture, whatever reply says: the words are this
// server's own, not the API's. Without ServeImages, both are a 404.
func (s *Server) ServeImages(reply func(n int, req codexapi.ImageRequest) ImageReply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draw = reply
}

// Drawn returns every request for a picture so far, oldest first, each
// with the headers it came with. One with Images went to /images/edits,
// one without to /images/generations.
func (s *Server) Drawn() []codexapi.ImageRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.drawn)
}

func (s *Server) serveImages(w http.ResponseWriter, r *http.Request, reply func(int, codexapi.ImageRequest) ImageReply, valid func(string) bool) {
	var req codexapi.ImageRequest
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	bad := func(message string) {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Message: "apitest: " + message})
	}
	if err != nil {
		bad(err.Error())
		return
	}
	req.Header = r.Header.Clone()
	s.mu.Lock()
	s.drawn = append(s.drawn, req)
	n := len(s.drawn)
	s.mu.Unlock()
	if token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); valid != nil && !valid(token) {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusUnauthorized, Type: "invalid_request_error",
			Code: "invalid_api_key", Message: "Incorrect API key provided: " + token + "."})
		return
	}
	switch {
	case req.Model == "" || req.Prompt == "":
		bad("a picture without a model or a prompt")
		return
	case strings.HasSuffix(r.URL.Path, "/edits") != (len(req.Images) > 0):
		bad("a change without a picture, or a new one with")
		return
	}
	for _, p := range req.Images {
		_, b64, ok := strings.Cut(p.ImageURL, ";base64,")
		file, err := base64.StdEncoding.DecodeString(b64)
		if !ok || err != nil || !strings.HasPrefix(http.DetectContentType(file), "image/") {
			bad("one of the images is not a data URL of a picture")
			return
		}
	}
	got := reply(n, req)
	if got.Hold != nil {
		select {
		case <-got.Hold:
		case <-r.Context().Done():
			return
		}
	}
	switch {
	case got.HangUp:
		hangUp()
	case got.Err != nil:
		writeError(w, got.Err)
	case got.Body != nil:
		_, _ = w.Write(got.Body)
	default:
		if got.Image == nil {
			got.Image = Picture(64, 40, color.White)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"created": 1, "background": req.Background, "model": req.Model, "output_format": "png",
			"quality": req.Quality, "size": req.Size, "usage": got.Usage,
			"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(got.Image)}}})
	}
}

// Picture is a PNG of w by h pixels, all of it in the color c: a small
// file, quickly made, and told from another by its color.
func Picture(w, h int, c color.Color) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	_ = png.Encode(&b, m) // into memory: it cannot fail
	return b.Bytes()
}
