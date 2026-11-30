package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestLiveTurn holds the loop to the real API: one turn with a real model,
// on the boxes of the other tests. Box A says the number is in box C, so
// the model cannot ask for both at once: it needs two rounds of tools, one
// after the other, and a third request to answer. The fake model's
// scripts assume a real model goes round like this; here one does.
//
// It runs only with KCODEX_LIVE=1 (make live), like TestLive in modeltest.
func TestLiveTurn(t *testing.T) {
	if os.Getenv("KCODEX_LIVE") != "1" {
		t.Skip("calls the real API (3 requests or so): set KCODEX_LIVE=1 and OPENAI_API_KEY to run it")
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		t.Fatal("KCODEX_LIVE=1 but OPENAI_API_KEY is not set")
	}
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	name := os.Getenv("KCODEX_LIVE_MODEL")
	if name == "" {
		name = "gpt-6-luna"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cfg, _ := newTurn(model.Streaming{Client: &codexapi.Client{BaseURL: base, APIKey: key}})
	cfg.ModelName = name
	cfg.Reasoning = &codexapi.Reasoning{Effort: "low"}
	h := newHistory()

	res, err := engine.RunTurn(ctx, cfg, h, "先打开 A 盒子，照着里面的提示找到那个数字，告诉我是多少。")
	if err != nil {
		t.Fatal(err)
	}
	var opened []string
	for _, it := range h.ForPrompt() {
		if it.Type == "function_call" {
			var args struct{ Name string }
			_ = json.Unmarshal([]byte(it.Arguments), &args)
			opened = append(opened, args.Name)
		}
	}
	t.Logf("%d requests, opened %v, answer %q", res.Requests, opened, res.LastMessage)
	if len(opened) < 2 || opened[0] != "A" || opened[len(opened)-1] != "C" {
		t.Errorf("opened %v, want A first and C last", opened)
	}
	if res.Requests < 3 {
		t.Errorf("%d requests, want at least 3: two rounds of tools, then the answer", res.Requests)
	}
	if !strings.Contains(res.LastMessage, boxes["C"]) {
		t.Errorf("answer %q does not have the number %s", res.LastMessage, boxes["C"])
	}
	if err := modeltest.PairingError(h.ForPrompt()); err != nil {
		t.Error(err)
	}
}
