package tokencount

import (
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// counted are the texts in testdata, each with how many tokens it took: what
// OpenAI's /v1/responses/input_tokens said of a message with it, less what it
// said of the message without (gpt-6-luna, 2026-12-30; gpt-6.2-sol and gpt-5.5
// said the same of readme). All of them were made up, or are kcodex's own.
//
// The rules of Text were made to fit the first nine. The rest came after, to
// see whether they hold; those that write another alphabet, box drawing and
// emoji added the last two.
var counted = []struct {
	name   string
	tokens int
}{
	{"en", 376}, {"zh", 416}, {"go", 1401}, {"json", 2117}, {"log", 1734}, {"test", 901}, {"hash", 1878}, {"readme", 901}, {"base64", 2189},
	{"py", 868}, {"toml", 1833}, {"diff", 551}, {"ls", 1483}, {"trace", 1017}, {"html", 1843}, {"uuid", 1218}, {"ja", 450}, {"ru", 232},
	{"tree", 413}, {"emoji", 444}, {"ko", 294},
}

// TestTextAgainstTheServer: of every kind of text, Text is within a quarter of
// what the server counts. By the byte, some are off by more than half: that is
// logged beside it (go test -v), for whoever thinks of going back.
func TestTextAgainstTheServer(t *testing.T) {
	for _, tt := range counted {
		b, err := os.ReadFile("testdata/" + tt.name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		is := func(n int64) float64 { return float64(n) / float64(tt.tokens) }
		n, bytes := Text(string(b)), int64(len(b)+3)/4
		t.Logf("%-7s %5d bytes  the server %5d   Text %5d (%.2f)   by the byte %5d (%.2f)", tt.name, len(b), tt.tokens, n, is(n), bytes, is(bytes))
		if r := is(n); r < 0.8 || r > 1.25 {
			t.Errorf("%s: %d tokens, where the server counts %d", tt.name, n, tt.tokens)
		}
	}
}

func TestText(t *testing.T) {
	for _, tt := range []struct {
		text string
		want int64
	}{
		{"", 0},
		{"the", 1},
		{"the cat sat", 3},          // a space goes with the word after it
		{"  the\n\n\tcat", 4},       // more than one of them is one token
		{"internationalization", 4}, // 8 letters, and 12 more
		{"TestReport", 2},
		{"HTTP", 1},
		{"HTTPServer", 2},
		{"R", 1},
		{"2031", 2},
		{"2031-05-06", 6}, // 2031, -, 05, -, 06
		{`{"path":"go.mod"}`, 7},
		{"::::", 2},
		{"夜里开店", 3},
		{"夜里", 2}, // one and a half
		{"Ночная", 2},
		{"夜Ночная店", 4}, // three quarters, two, three quarters
		{"→ ✓", 2},
		{"🚀🚀", 4},
		{strings.Repeat("a", 4000), 999},
		{"\xff\xfe", 2}, // no character: each is taken for a symbol
	} {
		if got := Text(tt.text); got != tt.want {
			t.Errorf("Text(%q) = %d, want %d", tt.text, got, tt.want)
		}
	}
}

// TestTextWhole: whatever the text, it comes to an end; more text is never
// less; and a text cut in two is what it was whole, to within two tokens: a
// history can be added up by its items.
func TestTextWhole(t *testing.T) {
	r := rand.New(rand.NewPCG(88, 0))
	pieces := []string{"a", "Z", "the", " ", "\n", "7", "2031", "{", "\"", "夜", "ночь", "→", "🚀", "é", "\x00", "\xe5", "\xff", "_"}
	for range 5000 {
		var b strings.Builder
		for range r.IntN(12) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		s := b.String()
		at := r.IntN(len(s) + 1)
		for at < len(s) && !utf8.RuneStart(s[at]) { // between two characters
			at++
		}
		whole, head, tail := Text(s), Text(s[:at]), Text(s[at:])
		if head > whole || head+tail < whole-2 || head+tail > whole+2 {
			t.Fatalf("%q is %d, cut at %d %d and %d", s, whole, at, head, tail)
		}
	}
}

func BenchmarkText(b *testing.B) {
	for _, name := range []string{"en", "log", "zh"} {
		text, err := os.ReadFile("testdata/" + name + ".txt")
		if err != nil {
			b.Fatal(err)
		}
		s := string(text)
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(s)))
			for b.Loop() {
				Text(s)
			}
		})
	}
}
