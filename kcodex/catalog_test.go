package kcodex

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestConfigModels: with Config.Models, the Agent finds its model in the
// catalog the server sent, and a session's first turn already takes the
// settings fit to it: high, which the model does not list, goes as
// medium. Not with Config.Catalog as well. Lesson 34.
func TestConfigModels(t *testing.T) {
	body := []byte(`{"models": [{"slug": "corp-coder", "display_name": "Corp Coder", "visibility": "list", "priority": 1,
		"supported_in_api": true, "default_reasoning_level": "medium", "supported_reasoning_levels": [
			{"effort": "low", "description": "fast"}, {"effort": "medium", "description": "balanced"}],
		"support_verbosity": false, "shell_type": "shell_command", "truncation_policy": {"mode": "tokens", "limit": 10000},
		"context_window": 64000}]}`)
	mgr := models.NewManager(models.Source{Only: true,
		Fetch: func(context.Context, string) (*codexapi.ModelsReply, error) {
			return &codexapi.ModelsReply{Body: body, ETag: `"v1"`}, nil
		}}, nil)
	if err := mgr.Refresh(t.Context(), models.Online); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Answer("好。"))
	a, err := New(Config{Model: m, ModelName: "corp-coder", Effort: "high", Models: mgr})
	if err != nil {
		t.Fatal(err)
	}
	if info := a.Model(); info.Origin != models.Provider || info.ContextWindow != 64_000 {
		t.Errorf("Model() from %v, window %d", info.Origin, info.ContextWindow)
	}
	s := a.Start(t.Context())
	defer func() { _ = s.Close() }()
	if _, err := s.Run(t.Context(), "说好", nil); err != nil {
		t.Fatal(err)
	}
	if p := m.Prompts(); len(p) != 1 || p[0].Reasoning == nil || p[0].Reasoning.Effort != "medium" {
		t.Errorf("sent %+v", p)
	}

	if _, err := New(Config{Model: m, ModelName: "corp-coder", Catalog: &models.Catalog{}, Models: mgr}); err == nil {
		t.Error("Catalog and Models, and no error")
	}
}
