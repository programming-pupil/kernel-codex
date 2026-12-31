package config

import (
	"strings"
	"testing"
)

// TestAutoCompactKeys: the keys that say when a conversation is made short,
// with Codex's names and values. A wrong one is said to be wrong, where it stands,
// and what would be right. Lesson 96.
func TestAutoCompactKeys(t *testing.T) {
	r := newRepo(t)
	load := func(keys string) (Values, error) {
		r.user(keys)
		return r.load("").Values()
	}
	v, err := load("model_auto_compact_token_limit = 60000\nmodel_auto_compact_token_limit_scope = \"body_after_prefix\"\nmodel_post_turn_compact_threshold_percent = 70\n")
	if err != nil || v.ModelAutoCompactTokenLimit != 60_000 || v.ModelAutoCompactTokenLimitScope != "body_after_prefix" || v.ModelPostTurnCompactThresholdPercent != 70 {
		t.Errorf("%d, %q, %d, %v", v.ModelAutoCompactTokenLimit, v.ModelAutoCompactTokenLimitScope, v.ModelPostTurnCompactThresholdPercent, err)
	}
	if v, err := load("model_async_compact_threshold_percent = 65\n"); err != nil || v.ModelAsyncCompactThresholdPercent != 65 { // Lesson 104
		t.Errorf("%d, %v", v.ModelAsyncCompactThresholdPercent, err)
	}
	if v, err := load("model_idle_compact_lead_minutes = 29\nmodel_idle_compact_min_tokens = 40000\n"); err != nil || v.ModelIdleCompactLeadMinutes != 29 || v.ModelIdleCompactMinTokens != 40_000 { // Lesson 105
		t.Errorf("%d, %d, %v", v.ModelIdleCompactLeadMinutes, v.ModelIdleCompactMinTokens, err)
	}
	if v, err := load("model_context_reminder_tokens = 9000\n"); err != nil || v.ModelContextReminderTokens != 9_000 { // Lesson 106
		t.Errorf("%d, %v", v.ModelContextReminderTokens, err)
	}
	for keys, want := range map[string]string{
		`model_auto_compact_token_limit_scope = "body"`:   `want "total" or "body_after_prefix"`,
		"model_post_turn_compact_threshold_percent = 101": "want 0 to 100",
		"model_post_turn_compact_threshold_percent = -1":  "want 0 to 100",
		"model_async_compact_threshold_percent = 90":      "want 1 to 89, for at 90% of the window the conversation is made short; the feature async_compaction, off, does without", // Lesson 104
		"model_async_compact_threshold_percent = -1":      "want 1 to 89, for at 90% of the window the conversation is made short; the feature async_compaction, off, does without",
		"model_idle_compact_lead_minutes = 30":            "want 1 to 29, for the server may drop the conversation half an hour after it had it last; the feature idle_compaction, off, has none written", // Lesson 105
		"model_idle_compact_lead_minutes = -1":            "want 1 to 29, for the server may drop the conversation half an hour after it had it last; the feature idle_compaction, off, has none written",
		"model_idle_compact_min_tokens = -1":              "want 0 or more",
		"model_context_reminder_tokens = -1":              "want 0 or more; the feature token_budget, off, has the model told nothing", // Lesson 106
	} {
		_, err := load(keys + "\n")
		if key, _, _ := strings.Cut(keys, " ="); err == nil || !strings.Contains(err.Error(), key) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: %v; want the key, and %s", keys, err, want)
		}
	}
}

// TestCompactWith: the model or the server, and nothing else. Lesson 102.
func TestCompactWith(t *testing.T) {
	r := newRepo(t)
	for keys, want := range map[string]string{"": "", `compact_with = "server"`: "server", `compact_with = "model"`: "model"} {
		r.user(keys + "\n")
		if v, err := r.load("").Values(); err != nil || v.CompactWith != want {
			t.Errorf("%s: %q, %v", keys, v.CompactWith, err)
		}
	}
	r.user("compact_with = \"v2\"\n")
	if _, err := r.load("").Values(); err == nil || !strings.Contains(err.Error(), `want "model" or "server"`) {
		t.Errorf("v2: %v", err)
	}
}
