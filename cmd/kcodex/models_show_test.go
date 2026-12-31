package main

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestCompactAt: what kcodex debug models says of the line, for each way to move it.
// Lesson 96.
func TestCompactAt(t *testing.T) {
	m := models.Info{ContextWindow: 100_000, EffectiveContextWindowPercent: 95}
	for _, tc := range []struct {
		cfg  config.Values
		want string
	}{
		{config.Values{}, "90,000 (90% of the window); the summary is begun at 80,000"},
		{config.Values{ModelAutoCompactTokenLimit: 40_000}, "40,000 (model_auto_compact_token_limit = 40,000); the summary is begun at 35,556"},
		{config.Values{ModelAutoCompactTokenLimit: 99_000}, "90,000 (model_auto_compact_token_limit = 99,000: held to 90% of the window); the summary is begun at 80,000"},
		{config.Values{ModelAutoCompactTokenLimit: 92_000, ModelAutoCompactTokenLimitScope: "body_after_prefix"},
			"92,000 (model_auto_compact_token_limit = 92,000), of what comes after the first request; at 95,000 in any case; the summary is begun at 80,000"},
		{config.Values{ModelPostTurnCompactThresholdPercent: 50}, "90,000 (90% of the window); once a turn is over, at 47,500 (50% of the usable); the summary is begun at 80,000"},
		{config.Values{ModelIdleCompactLeadMinutes: 12}, "90,000 (90% of the window); the summary is begun at 80,000"},
		{config.Values{ModelAsyncCompactThresholdPercent: 65}, "90,000 (90% of the window); the summary is begun at 65,000"}, // Lesson 104
		{config.Values{Features: map[string]bool{"async_compaction": false}}, "90,000 (90% of the window)"},
		{config.Values{Features: map[string]bool{"async_compaction": false, "idle_compaction": true}}, "90,000 (90% of the window); while nobody is there, one is written 5 min before the cache may be gone, if it is worth it"}, // Lesson 105
		{config.Values{ModelIdleCompactLeadMinutes: 12, ModelIdleCompactMinTokens: 40_000, Features: map[string]bool{"async_compaction": false, "idle_compaction": true}},
			"90,000 (90% of the window); while nobody is there, one is written 12 min before the cache may be gone, if it is worth it, from 40,000 on"},
		{config.Values{Features: map[string]bool{"async_compaction": false, "token_budget": true}}, "90,000 (90% of the window); the model is told once with 6,144 left"}, // Lesson 106
		{config.Values{ModelContextReminderTokens: 9_000, Features: map[string]bool{"async_compaction": false, "token_budget": true}}, "90,000 (90% of the window); the model is told once with 9,000 left"},
		{config.Values{Features: map[string]bool{"auto_compaction": false}}, "never (auto_compaction is off)"},
	} {
		if got := compactAt(modelOverrides(tc.cfg).Apply(m), tc.cfg); got != tc.want {
			t.Errorf("%q,\nwant %q", got, tc.want)
		}
	}
}

// TestDebugModelsCompact: and in its place in the list.
func TestDebugModelsCompact(t *testing.T) {
	for config, want := range map[string]string{
		"model_post_turn_compact_threshold_percent = 60\n": "auto-compact at:   244,800 (90% of the window); once a turn is over, at 155,040 (60% of the usable); the summary is begun at 217,600\n",
		"model_async_compact_threshold_percent = 50\n":     "auto-compact at:   244,800 (90% of the window); the summary is begun at 136,000\n", // Lesson 104
	} {
		profileHome(t, config, "")
		workDir(t)
		var stdout, stderr strings.Builder
		if code := run([]string{"debug", "models", "gpt-6-luna"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("no line %q in\n%s", want, stdout.String())
		}
	}
}
