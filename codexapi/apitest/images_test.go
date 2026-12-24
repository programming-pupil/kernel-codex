package apitest_test

import (
	"context"
	"encoding/base64"
	"image/color"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
)

// TestServeImages: the server draws a new picture and changes one, keeps
// what it was asked, and refuses what the API could not do.
func TestServeImages(t *testing.T) {
	s := apitest.New(t)
	c := &codexapi.Client{BaseURL: s.URL(), APIKey: "k"}
	ctx := context.Background()
	req := codexapi.ImageRequest{Model: "m", Prompt: "a mug"}
	if _, err := c.DrawImage(ctx, req); err == nil || err.Error() != "HTTP 404: 404 page not found" {
		t.Errorf("a server that draws nothing: %v", err)
	}
	blue := apitest.Picture(8, 8, color.RGBA{B: 255, A: 255})
	s.ServeImages(func(n int, req codexapi.ImageRequest) apitest.ImageReply {
		if n == 2 {
			return apitest.ImageReply{Image: blue, Usage: codexapi.ImageUsage{InputTokens: 9, OutputTokens: 7}}
		}
		return apitest.ImageReply{}
	})
	first, err := c.DrawImage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Images = []codexapi.ImageSource{{ImageURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(first.Image)}}
	second, err := c.DrawImage(ctx, req)
	if err != nil || string(second.Image) != string(blue) || second.Usage.OutputTokens != 7 {
		t.Errorf("%+v, %v", second, err)
	}
	got := s.Drawn()
	if len(got) != 2 || len(got[0].Images) != 0 || len(got[1].Images) != 1 || got[1].Header.Get("Authorization") != "Bearer k" {
		t.Errorf("asked: %+v", got)
	}
	for _, bad := range []codexapi.ImageRequest{{Prompt: "p"}, {Model: "m"}, {Model: "m", Prompt: "p", Images: []codexapi.ImageSource{{ImageURL: "cup.png"}}}} {
		if _, err := c.DrawImage(ctx, bad); err == nil {
			t.Errorf("%+v: accepted", bad)
		}
	}
}
