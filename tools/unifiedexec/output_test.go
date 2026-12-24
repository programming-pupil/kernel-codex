package unifiedexec

import (
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/models"
)

// put writes each of ss to b, in turn.
func put(b *headTail, ss ...string) {
	for _, s := range ss {
		_, _ = b.Write([]byte(s)) // never fails
	}
}

func TestHeadTailKeepsTheStartAndTheEnd(t *testing.T) {
	b := newHeadTail(10)
	put(b, "abc", "defg", "hijkl", "mnopqrstu", "vwxyz")
	if got, want := string(b.head)+"|"+string(b.tail), "abcde|vwxyz"; got != want {
		t.Errorf("kept %q, want %q", got, want)
	}
	if b.omitted != 16 || b.total() != 26 {
		t.Errorf("omitted %d of %d, want 16 of 26", b.omitted, b.total())
	}
	if got, want := b.text(), "abcde\n... 16 bytes omitted ...\nvwxyz"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
}

func TestHeadTailOneWriteLongerThanTheTail(t *testing.T) {
	b := newHeadTail(10)
	put(b, "0123456")       // head 01234, tail 56
	put(b, "abcdefghijklm") // fills the tail alone
	if got := string(b.head) + "|" + string(b.tail); got != "01234|ijklm" {
		t.Errorf("kept %q", got)
	}
	if b.omitted != 10 {
		t.Errorf("omitted %d, want 10", b.omitted)
	}
}

func TestHeadTailNothingDroppedNoMarker(t *testing.T) {
	b := newHeadTail(maxOutputBytes)
	put(b, "hello\n")
	if b.text() != "hello\n" || b.empty() {
		t.Errorf("text %q", b.text())
	}
	if !newHeadTail(8).empty() {
		t.Error("a new buffer is not empty")
	}
}

func TestHeadTailSplitRuneReadsAsReplacement(t *testing.T) {
	b := newHeadTail(4)
	put(b, "中中中") // 9 bytes: head keeps 2 of the first 中, tail 2 of the last
	if got := b.text(); got != "\uFFFD\n... 5 bytes omitted ...\n\uFFFD" {
		t.Errorf("text %q", got)
	}
}

func TestTruncateTokensKeepsBothEnds(t *testing.T) {
	s := "token one token two token three token four token five" // 53 bytes
	got := truncate(s, budget{tokens: true, limit: 4})           // 16 bytes
	if want := "token on…10 tokens truncated…ken five"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if truncate(s, budget{tokens: true, limit: 14}) != s {
		t.Error("cut what fits")
	}
}

func TestTruncateCutsBetweenRunes(t *testing.T) {
	s := strings.Repeat("中", 10)                       // 30 bytes
	got := truncate(s, budget{tokens: true, limit: 2}) // 8 bytes: 4 floors to 3, 30-4 ceils to 27
	if want := "中…6 tokens truncated…中"; got != want {
		t.Errorf("tokens: got %q, want %q", got, want)
	}
	got = truncate(s, budget{limit: 8})
	if want := "中…8 chars truncated…中"; got != want {
		t.Errorf("bytes: got %q, want %q", got, want)
	}
}

func TestRenderWarnsWhenCut(t *testing.T) {
	s := "token one token two token three token four token five"
	got := render(s, 0, budget{tokens: true, limit: 4}, 10)
	want := "Warning: truncated output (original token count: 14)\nTotal output lines: 1\n\n" +
		"token on…10 tokens truncated…ken five"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := render("a\nb\n", 0, budget{tokens: true, limit: 4}, 1); got != "a\nb\n" {
		t.Errorf("not cut: %q", got)
	}
}

// Codex's exec_command_tool_output_preserves_omission_metadata_when_truncated
// (core/src/tools/context_tests.rs): text with the marker, cut again.
func TestRenderKeepsTheOmissionMarkerOnce(t *testing.T) {
	marker := omissionMarker(123_456)
	text := "HEAD-" + strings.Repeat("a", 100) + "\n" + marker + "\nTAIL-" + strings.Repeat("z", 100)
	got := render(text, 123_456, budget{tokens: true, limit: 4}, 42_000)
	if !strings.HasPrefix(got, "Warning: truncated output (original token count: 42000)\n"+marker+"\n\n") {
		t.Errorf("got %q", got)
	}
	if n := strings.Count(got, marker); n != 1 {
		t.Errorf("the marker %d times", n)
	}
	// Not cut, but bytes were dropped before: the marker goes first if
	// the text lost it.
	if got := render("remaining output", 123_456, budget{tokens: true, limit: 100}, 42_000); got != marker+"\nremaining output" {
		t.Errorf("got %q", got)
	}
}

func TestOutputBudgetIsTheSmaller(t *testing.T) {
	tokens := models.TruncationPolicy{Mode: models.Tokens, Limit: 10_000}
	bytes := models.TruncationPolicy{Mode: models.Bytes, Limit: 10_000}
	for _, c := range []struct {
		max   int
		model models.TruncationPolicy
		want  budget
	}{
		{4, tokens, budget{true, 4}},
		{DefaultMaxOutputTokens, tokens, budget{true, 10_000}},
		{50_000, tokens, budget{true, 10_000}}, // asked for more than the policy: capped
		{1_000, bytes, budget{true, 1_000}},    // 4000 bytes < 10000
		{10_000, bytes, budget{false, 10_000}},
		{50_000, models.TruncationPolicy{}, budget{true, 50_000}}, // no policy: no cap
	} {
		if got := outputBudget(c.max, c.model); got != c.want {
			t.Errorf("outputBudget(%d, %v) = %v, want %v", c.max, c.model, got, c.want)
		}
	}
}

// Codex's exec_command_tool_output_formats_truncated_response.
func TestOutputTextHeader(t *testing.T) {
	o := Output{ChunkID: "abc123", Wall: 1250 * time.Millisecond, ExitCode: 0, OriginalTokens: 10,
		text: "token one token two token three token four token five"}
	got := o.Text(4, models.TruncationPolicy{Mode: models.Tokens, Limit: 10_000})
	want := "Chunk ID: abc123\nWall time: 1.2500 seconds\nProcess exited with code 0\nOriginal token count: 10\nOutput:\n" +
		"Warning: truncated output (original token count: 14)\nTotal output lines: 1\n\n" +
		"token on…10 tokens truncated…ken five"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	o = Output{ChunkID: "0f9e8d", Wall: 10 * time.Second, SessionID: 1000, OriginalTokens: 2, text: "hi\n"}
	got = o.Text(DefaultMaxOutputTokens, models.TruncationPolicy{})
	want = "Chunk ID: 0f9e8d\nWall time: 10.0000 seconds\nProcess running with session ID 1000\nOriginal token count: 2\nOutput:\nhi\n"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestLineCount(t *testing.T) {
	for s, want := range map[string]int{"": 0, "a": 1, "a\n": 1, "a\nb": 2, "\n\n": 2} {
		if got := lineCount(s); got != want {
			t.Errorf("lineCount(%q) = %d, want %d", s, got, want)
		}
	}
}
