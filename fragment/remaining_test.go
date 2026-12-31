package fragment_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestLowWords: an entry's words are used if they send the model to no tool that it does not
// have; the marks may be in them, and are there once. Lesson 106.
func TestLowWords(t *testing.T) {
	codex := "<context_window_reminder>\nOnly {n_remaining} tokens remain. Save notes with the `notes` tool, then call `functions.new_context`.\n</context_window_reminder>"
	for _, tt := range []struct {
		entry, has string
		want, err  string
	}{
		{"剩 {n_remaining}。", "", "\n剩 9,200。\n", ""},
		{"剩 {n_remaining}。看 `summary.md`，别看 `TODO`。", "", "\n剩 9,200。看 `summary.md`，别看 `TODO`。\n", ""}, // no tools
		{codex, "notes new_context", "\nOnly 9,200 tokens remain. Save notes with the `notes` tool, then call `functions.new_context`.\n", ""},
		{codex, "new_context", "", "token_budget.reminder_message_template names notes, a tool the model does not have"},
		{codex, "notes", "", "token_budget.reminder_message_template names new_context, a tool the model does not have"},
		{strings.Repeat("a", 2_001), "", "", "token_budget.reminder_message_template has 2001 bytes, more than 2000"},
		{" ", "", "", "token_budget.reminder_message_template has nothing in it"},
	} {
		m := models.Info{ModelMessages: models.ModelMessages{TokenBudget: models.TokenBudgetMessages{ReminderMessageTemplate: &tt.entry}}}
		w, err := fragment.LowWords(m, func(name string) bool { return strings.Contains(" "+tt.has+" ", " "+name+" ") })
		if errText(err) != tt.err || w.Catalog != (tt.err == "") || !w.Catalog && w.Text != fragment.LowSummedUp {
			t.Errorf("%.40q: %+v, %v", tt.entry, w, err)
		}
		it := fragment.Low(w.Text, 9_214)
		if body, ok := fragment.Body(fragment.ContextReminder, it.Content[0].Text); !ok || it.Role != "developer" || tt.want != "" && body != tt.want {
			t.Errorf("%.40q: %s %q", tt.entry, it.Role, it.Content[0].Text)
		}
	}
	for left, want := range map[int64]string{0: "about 0 ", 99: "about 0 ", 1_050: "about 1,000 ", 950: "about 900 ", 123_456: "about 123,400 ", 1_034_567: "about 1,034,500 "} {
		if text := fragment.RoomAgain(left).Content[0].Text; !strings.Contains(text, want) {
			t.Errorf("%d: %q", left, text)
		}
	}
}
