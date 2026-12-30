package excerpt

import (
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/models"
)

func TestMiddleKeepsBothEnds(t *testing.T) {
	s := "token one token two token three token four token five" // 53 bytes
	got := Middle(s, InTokens(4))                                // 16 bytes
	if want := "token on…10 tokens truncated…ken five"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if Middle(s, InTokens(14)) != s {
		t.Error("cut what fits")
	}
	// Longer than 24 tokens, and half of it is not longer than 12, whichever.
	s = "é\n" + strings.Repeat("a", 90) + "\r"
	if got, want := Middle(s, InTokens(24)), "é\n"+strings.Repeat("a", 44)+"…1 tokens truncated…"+strings.Repeat("a", 45)+"\r"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMiddleCutsBetweenRunes(t *testing.T) {
	s := strings.Repeat("中", 10)  // 30 bytes
	got := Middle(s, InTokens(2)) // 8 bytes: 4 floors to 3, 30-4 ceils to 27
	if want := "中…6 tokens truncated…中"; got != want {
		t.Errorf("tokens: got %q, want %q", got, want)
	}
	got = Middle(s, Limit{Mode: models.Bytes, Limit: 8})
	if want := "中…8 chars truncated…中"; got != want {
		t.Errorf("bytes: got %q, want %q", got, want)
	}
}

func TestLeast(t *testing.T) {
	tokens := models.TruncationPolicy{Mode: models.Tokens, Limit: 10_000}
	bytes := models.TruncationPolicy{Mode: models.Bytes, Limit: 10_000}
	for _, c := range []struct {
		max   int
		model models.TruncationPolicy
		want  Limit
	}{
		{4, tokens, InTokens(4)},
		{Default, tokens, InTokens(10_000)},
		{50_000, tokens, InTokens(10_000)}, // asked for more than the policy: capped
		{1_000, bytes, InTokens(1_000)},    // 4000 bytes < 10000
		{10_000, bytes, bytes},
		{50_000, models.TruncationPolicy{}, InTokens(Default)}, // no policy: Default, not no cap
	} {
		if got := Least(c.max, c.model); got != c.want {
			t.Errorf("Least(%d, %v) = %v, want %v", c.max, c.model, got, c.want)
		}
	}
}

func TestLines(t *testing.T) {
	for s, want := range map[string]int{"": 0, "a": 1, "a\n": 1, "a\nb": 2, "\n\n": 2} {
		if got := Lines(s); got != want {
			t.Errorf("Lines(%q) = %d, want %d", s, got, want)
		}
	}
}

// counted are texts of tokencount/testdata, four times over and more, cut to
// 1,000 tokens: how many the server counted of what was left
// (/v1/responses/input_tokens, gpt-6-luna, 2026-12-30), where 4 bytes are a
// token, and where Middle cut it.
var counted = []struct {
	name        string
	bytes, both int
}{
	{"en", 863, 863}, {"zh", 1059, 1052}, {"go", 1074, 931}, {"json", 1662, 984}, {"log", 1778, 1008}, {"test", 1216, 874},
	{"hash", 2321, 1071}, {"ls", 2067, 1112}, {"trace", 1750, 943}, {"html", 1610, 963}, {"uuid", 2229, 992}, {"ja", 1108, 1104},
}

// TestMiddleAgainstTheServer: of whatever kind a text is, what is left of it is
// about as long as was said. That is with the texts as they are cut today: one
// cut another way was not counted.
func TestMiddleAgainstTheServer(t *testing.T) {
	for _, tt := range counted {
		b, err := os.ReadFile("../tokencount/testdata/" + tt.name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		left := Middle(strings.Repeat(string(b), 1+16_000/len(b)), InTokens(1000))
		is := float64(Tokens(left)) / float64(tt.both)
		t.Logf("%-5s %4d bytes left: the server counts %4d tokens, Tokens %4d; of the 4,000 bytes Codex leaves, %4d", tt.name, len(left), tt.both, Tokens(left), tt.bytes)
		if is < 0.8 || is > 1.25 || tt.both > 1150 {
			t.Errorf("%s: %d tokens left, where the server counts %d", tt.name, Tokens(left), tt.both)
		}
	}
}

func TestTokens(t *testing.T) {
	for _, tt := range []struct {
		text string
		want int
	}{
		{"", 0},
		{"internationalization", 5}, // 20 bytes; by the characters 4
		{"2031-05-06\n", 7},         // 11 bytes are 3; by the characters 7
		{strings.Repeat(" ", 4000), 1000},
	} {
		if got := Tokens(tt.text); got != tt.want {
			t.Errorf("Tokens(%.30q) = %d, want %d", tt.text, got, tt.want)
		}
	}
}

// pieces is what a random text is made of: words, numbers, marks, scripts, an
// emoji of one character and one of several, long runs.
var pieces = []string{"the ", "ok", "2031-05-06", "\n", "\n\n", "    ", "{\"id\": 48213}", "HTTPServer", "夜里开店", "Ночная", "🚀", "👨‍👩‍👧", "é", "→", "9f3a", strings.Repeat("a", 90), strings.Repeat(" ", 200), "\r", "\x00"}

func random(r *rand.Rand, n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(pieces[r.IntN(len(pieces))])
	}
	return b.String()
}

// TestMiddleKeeps: whatever the text and the limit, a text that fits stays as it
// is, and of one that does not the start and the end stay, to the letter and
// within the limit, each about half of it; the number in the middle is how much
// is not there.
func TestMiddleKeeps(t *testing.T) {
	r := rand.New(rand.NewPCG(91, 1))
	for range 3000 {
		s := random(r, r.IntN(120))
		l := InTokens(r.Int64N(200))
		if r.IntN(3) == 0 {
			l = Limit{Mode: models.Bytes, Limit: r.Int64N(800)}
		}
		got := Middle(s, l)
		if Fits(s, l) {
			if got != s {
				t.Fatalf("%q fits %v, and is now %q", s, l, got)
			}
			continue
		}
		at, end, said := strings.Index(got, "…"), strings.LastIndex(got, "…")+len("…"), 0
		if at < 0 || !utf8.ValidString(got) {
			t.Fatalf("%q cut to %v: %q", s, l, got)
		}
		start, rest, left := got[:at], got[end:], len(got)-(end-at)
		mark := strings.Trim(got[at:end], "…")
		number, what, _ := strings.Cut(mark, " ")
		for _, c := range number {
			said = 10*said + int(c-'0')
		}
		if !strings.HasPrefix(s, start) || !strings.HasSuffix(s, rest) || left >= len(s) {
			t.Fatalf("%q cut to %v: %q is not its start and its end", s, l, got)
		}
		gone := s[len(start) : len(s)-len(rest)]
		is, room := Tokens(gone), l.Limit/2
		if what == "chars truncated" {
			is = utf8.RuneCountInString(gone)
		}
		if said != is {
			t.Fatalf("%q cut to %v: %q is gone, %d, and it says %q", s, l, gone, is, mark)
		}
		for _, half := range []string{start, rest} {
			if most := (Limit{Mode: l.Mode, Limit: l.Limit - room}); !Fits(half, most) {
				t.Fatalf("%q cut to %v: %q is more than half", s, l, half)
			}
		}
		if next, _ := utf8.DecodeRuneInString(gone); l.Mode == models.Tokens && 4*room > 100 && Fits(start+string(next)+strings.Repeat("a", 60), InTokens(room)) {
			t.Fatalf("%q cut to %v: %q could be longer", s, l, start)
		}
	}
}

func BenchmarkMiddle(b *testing.B) {
	line, err := os.ReadFile("../tokencount/testdata/log.txt")
	if err != nil {
		b.Fatal(err)
	}
	s := strings.Repeat(string(line), 3_000_000/len(line))
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		Middle(s, InTokens(Default))
	}
}
