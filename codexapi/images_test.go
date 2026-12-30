package codexapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestDrawImage: a new picture and a changed one go to two addresses, next
// to /responses, with the token; the reply's picture comes back decoded,
// with what it cost. The trace has neither picture in full.
func TestDrawImage(t *testing.T) {
	file := strings.Repeat("picture ", 100)
	b64 := base64.StdEncoding.EncodeToString([]byte(file))
	s := &searchServer{reply: `{"created":1,"data":[{"b64_json":"` + b64 + `"}],"model":"m-1","quality":"low","size":"1024x640",` +
		`"usage":{"input_tokens":32,"output_tokens":450,"total_tokens":482}}`}
	var trace strings.Builder
	c := &Client{BaseURL: "https://gw.test/openai/v1", APIKey: "test-key", HTTP: &http.Client{Transport: s}, Trace: &trace}
	req := ImageRequest{Model: "m", Prompt: "a mug", Background: "opaque", Quality: "low", Size: "auto", Header: http.Header{"X-Turn": {"t-1"}}}
	got, err := c.DrawImage(context.Background(), req)
	if err != nil || string(got.Image) != file || got.Model != "m-1" || got.Quality != "low" || got.Size != "1024x640" || got.Usage != (ImageUsage{InputTokens: 32, OutputTokens: 450}) {
		t.Fatalf("%+v, %v", got, err)
	}
	req.Images = []ImageSource{{"data:image/png;base64," + b64}}
	if _, err := c.DrawImage(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct{ url, body string }{
		{"https://gw.test/openai/v1/images/generations", `{"model":"m","prompt":"a mug","background":"opaque","quality":"low","size":"auto"}`},
		{"https://gw.test/openai/v1/images/edits", `{"model":"m","prompt":"a mug","images":[{"image_url":"data:image/png;base64,` + b64 + `"}],"background":"opaque","quality":"low","size":"auto"}`},
	} {
		r := s.got[i]
		if r.Method != http.MethodPost || r.URL.String() != want.url || r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("X-Turn") != "t-1" {
			t.Errorf("%s %s %v", r.Method, r.URL, r.Header)
		}
		if s.bodies[i] != want.body {
			t.Errorf("body %s", s.bodies[i])
		}
	}
	if strings.Contains(trace.String(), b64[:100]) || !strings.Contains(trace.String(), b64[:16]+"…(1068 bytes)") {
		t.Errorf("trace:\n%.2000s", trace.String())
	}
}

// TestDrawImageErrors: what is no picture is an error; one the server made
// is an *APIError with what it said.
func TestDrawImageErrors(t *testing.T) {
	for _, tt := range []struct {
		status      int
		reply, want string
	}{
		{200, `{"data":[]}`, "the image reply has no image"},
		{200, `{"data":[{"url":"https://example.test/a.png"}]}`, "the image reply has no image"},
		{200, `{"data":[{"b64_json":"@"}]}`, "the image in the reply cannot be decoded: illegal base64 data at input byte 0"},
		{200, `<html>`, `the image reply is not what was expected ("<html>"): invalid character '<' looking for beginning of value`},
		{400, `{"error":{"type":"image_generation_user_error","code":"moderation_blocked","message":"No."}}`, "HTTP 400 moderation_blocked: No."},
	} {
		s := &searchServer{reply: tt.reply, status: []int{tt.status}}
		c := &Client{BaseURL: "https://api.test/v1", APIKey: "k", HTTP: &http.Client{Transport: s}}
		_, err := c.DrawImage(context.Background(), ImageRequest{Model: "m", Prompt: "p"})
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s: %v", tt.reply, err)
		}
		if ae := (*APIError)(nil); errors.As(err, &ae) != (tt.status != 200) {
			t.Errorf("%s: %T", tt.reply, err)
		}
	}
}

// TestNeverSent: only where no connection came about is it certain that
// the server has made nothing.
func TestNeverSent(t *testing.T) {
	refused := &Client{BaseURL: "http://127.0.0.1:1/v1", APIKey: "k"}
	if _, err := refused.DrawImage(context.Background(), ImageRequest{}); err == nil || !NeverSent(err) {
		t.Errorf("no connection: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	for _, err := range []error{&url.Error{Op: "Post", Err: errors.New("EOF")}, ctx.Err(), &APIError{StatusCode: 500}, nil} {
		if NeverSent(err) {
			t.Errorf("%v: said never to have been sent", err)
		}
	}
}
