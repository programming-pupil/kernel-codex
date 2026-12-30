package excerpt

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

func TestParts(t *testing.T) {
	text, picture := codexapi.TextPart, codexapi.ImagePart("data:x")
	many := strings.Repeat("x", 400) // 100 tokens
	for _, tt := range []struct {
		name  string
		parts []codexapi.ContentPart
		limit int64
		want  string
	}{
		{"all of it fits", []codexapi.ContentPart{text("start"), picture, text("end")}, 10, "start|[image]|end"},
		{"a picture takes no room", []codexapi.ContentPart{picture, picture, text("end")}, 1, "[image]|[image]|end"},
		{"one text", []codexapi.ContentPart{text("head" + many + "tail")}, 2, "head…100 tokens truncated…tail"},
		{"one long text after a short one", []codexapi.ContentPart{text("head"), text(many + "tail")}, 2, "head|…100 tokens truncated…tail"},
		{"across two", []codexapi.ContentPart{text("head" + many), picture, text(many + "tail")}, 2, "head…200 tokens truncated…|[image]|tail"},
		{"two of five gone", []codexapi.ContentPart{text("head" + many), text(many), picture, text(many), text(many + "tail")}, 2,
			"head…400 tokens truncated…\n[omitted 2 text items ...]|[image]|tail"},
		{"nothing but the ends", []codexapi.ContentPart{text("head"), text(many), text("tail")}, 2, "head|…100 tokens truncated…|tail"},
		{"an empty one", []codexapi.ContentPart{text("head"), text(""), text(many + "tail")}, 2, "head||…100 tokens truncated…tail"},
	} {
		was := slices.Clone(tt.parts)
		left, cut := Parts(tt.parts, InTokens(tt.limit))
		if got := shown(left); got != tt.want || (cut.Of > 0) != strings.Contains(tt.want, "truncated") || cut.Read > int(tt.limit) {
			t.Errorf("%s: %q, want %q; %+v", tt.name, got, tt.want, cut)
		}
		if shown(was) != shown(tt.parts) {
			t.Errorf("%s: the caller's parts were changed", tt.name)
		}
	}
	left, cut := WarnedParts([]codexapi.ContentPart{picture, text("head\n" + many), text("tail")}, InTokens(2))
	if cut != (codexapi.Cut{Of: 103, Read: 2, Lines: 2}) {
		t.Errorf("%+v", cut)
	}
	got := shown(left)
	if want := "[image]|Warning: truncated output (original token count: 103)\nTotal output lines: 2\n\nhead…101 tokens truncated…|tail"; got != want {
		t.Errorf("with the warning: %q, want %q", got, want)
	}
}

func shown(parts []codexapi.ContentPart) string {
	var s []string
	for _, p := range parts {
		if p.Type == "input_image" {
			p.Text = "[image]"
		}
		s = append(s, p.Text)
	}
	return strings.Join(s, "|")
}

// TestPartsAreCutAsOne: wherever the parts begin and end, what is left of them
// is what would be left of all their text in one; and every picture is still
// there, with the same text before it, as far as it was not taken out.
func TestPartsAreCutAsOne(t *testing.T) {
	r := rand.New(rand.NewPCG(91, 2))
	omitted := regexp.MustCompile(`\n\[omitted (\d+) text items \.\.\.\]`)
	cut := 0
	for range 3000 {
		var parts []codexapi.ContentPart
		pictures := 0
		for range 1 + r.IntN(8) {
			if r.IntN(3) == 0 {
				parts, pictures = append(parts, codexapi.ImagePart("data:"+strings.Repeat("i", pictures))), pictures+1
			} else {
				parts = append(parts, codexapi.TextPart(random(r, r.IntN(30))))
			}
		}
		l := InTokens(r.Int64N(120))
		if r.IntN(3) == 0 {
			l = Limit{Mode: models.Bytes, Limit: r.Int64N(500)}
		}
		got, _ := Parts(parts, l)
		s := text(got)
		if n := len(parts) - len(got); n > 0 {
			m := omitted.FindStringSubmatch(s)
			if m == nil || m[1] != string(rune('0'+n)) {
				t.Fatalf("%q: %d parts are gone, and it says %q", parts, n, s)
			}
		}
		if s := omitted.ReplaceAllString(s, ""); s != Middle(text(parts), l) {
			t.Fatalf("%q cut to %v: %q, want %q", parts, l, s, Middle(text(parts), l))
		}
		if s != text(parts) {
			cut++
		}
		n := 0
		for _, p := range got {
			if p.Type == "input_image" {
				if p.ImageURL != "data:"+strings.Repeat("i", n) {
					t.Fatalf("%q: picture %d is %q", parts, n, p.ImageURL)
				}
				n++
			}
		}
		if n != pictures {
			t.Fatalf("%d pictures of %d are left", n, pictures)
		}
	}
	if cut < 1000 {
		t.Errorf("only %d were cut", cut)
	}
}

// TestGate: what was cut to the limit, with 100 tokens of a tool's own around
// it, goes through as it is; and so does what was cut at the gate.
func TestGate(t *testing.T) {
	for _, tt := range []struct{ limit, want Limit }{
		{Limit{}, InTokens(12_000)},
		{InTokens(10_000), InTokens(12_000)},
		{InTokens(300), InTokens(400)},
		{Limit{Mode: models.Bytes, Limit: 10_000}, Limit{Mode: models.Bytes, Limit: 12_000}},
		{Limit{Mode: models.Bytes, Limit: 1000}, Limit{Mode: models.Bytes, Limit: 1400}},
	} {
		if got := Gate(tt.limit); got != tt.want {
			t.Errorf("Gate(%v) = %v, want %v", tt.limit, got, tt.want)
		}
	}
	r := rand.New(rand.NewPCG(91, 3))
	for range 1000 {
		l := InTokens(1 + r.Int64N(300))
		if r.IntN(3) == 0 {
			l = Limit{Mode: models.Bytes, Limit: 1 + r.Int64N(1000)}
		}
		if s, _ := Warned(random(r, 400), l); !Fits(s, Gate(l)) {
			t.Fatalf("cut to %v and still too long for %v: %d bytes, %d tokens: %q", l, Gate(l), len(s), Tokens(s), s)
		}
	}
}
