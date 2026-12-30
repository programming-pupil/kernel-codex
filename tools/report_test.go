package tools

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestReportFitsTheGate: whatever a script shows, however it fails and however
// little of it the model wants, or keeps, the answer is cut once: it goes
// through the gate at the history as it is, with how the script went, and why
// it failed.
func TestReportFitsTheGate(t *testing.T) {
	r := rand.New(rand.NewPCG(91, 4))
	line := "2031-05-06 07:00:00 INFO order=48213 status=ok\n"
	for range 500 {
		policy := excerpt.InTokens(100 + r.Int64N(3000))
		if r.IntN(3) == 0 {
			policy = excerpt.Limit{Mode: models.Bytes, Limit: 400 + r.Int64N(12_000)}
		}
		var out codemode.Outcome
		for range r.IntN(5) {
			if out.Shown = append(out.Shown, codexapi.TextPart(strings.Repeat(line, r.IntN(300)))); r.IntN(3) == 0 {
				out.Shown = append(out.Shown, codexapi.ImagePart("data:x"))
			}
		}
		if r.IntN(2) == 0 {
			out.Err = errors.New("no such order")
		}
		for range r.IntN(3) {
			out.Unseen = append(out.Unseen, strings.Repeat(line, r.IntN(200)))
		}
		var asked *uint
		if r.IntN(2) == 0 {
			n := uint(r.IntN(2000))
			asked = &n
		}
		got := told(out, 0, "", "").result(policy, asked)
		text := got.Text
		for _, p := range got.Parts {
			text += p.Text
		}
		if !excerpt.Fits(text, excerpt.Gate(policy)) {
			t.Fatalf("a model that keeps %v and asked for %v gets %d tokens, %d bytes: it would be cut again", policy, asked, excerpt.Tokens(text), len(text))
		}
		if !strings.HasPrefix(text, "Script ") || out.Err != nil && !strings.Contains(text, "Script error:\nno such order") {
			t.Fatalf("how it went is not there: %.300q", text)
		}
	}
}

// TestReportNotesStay: a model that asks for ten tokens of what a script shows
// is told all the same why the script failed.
func TestReportNotesStay(t *testing.T) {
	ten := uint(10)
	out := codemode.Outcome{Shown: []codexapi.ContentPart{codexapi.TextPart(strings.Repeat("order 48213\n", 5000) + "end")}, Err: errors.New("the till is closed: " + strings.Repeat("x", 300))}
	got := told(out, 0, "", "").result(excerpt.Limit{}, &ten).Text
	if !strings.Contains(got, "tokens truncated…") || !strings.HasSuffix(got, "\nend\nScript error:\n"+out.Err.Error()) || len(got) > 500 {
		t.Errorf("%d bytes: %q", len(got), got)
	}
}
