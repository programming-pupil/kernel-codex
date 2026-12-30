package unifiedexec

import (
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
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

func TestRenderWarnsWhenCut(t *testing.T) {
	s := "token one token two token three token four token five"
	got, cut := render(s, 0, excerpt.InTokens(4), 10)
	want := "Warning: truncated output (original token count: 14)\nTotal output lines: 1\n\n" +
		"token on…10 tokens truncated…ken five"
	if got != want || cut != (codexapi.Cut{Of: 14, Read: 4, Lines: 1}) {
		t.Errorf("got %q, %+v\nwant %q", got, cut, want)
	}
	if got, cut := render("a\nb\n", 0, excerpt.InTokens(4), 1); got != "a\nb\n" || cut.Of != 0 {
		t.Errorf("not cut: %q", got)
	}
}

// Codex's exec_command_tool_output_preserves_omission_metadata_when_truncated
// (core/src/tools/context_tests.rs): text with the marker, cut again.
func TestRenderKeepsTheOmissionMarkerOnce(t *testing.T) {
	marker := omissionMarker(123_456)
	text := "HEAD-" + strings.Repeat("a", 100) + "\n" + marker + "\nTAIL-" + strings.Repeat("z", 100)
	got, cut := render(text, 123_456, excerpt.InTokens(4), 42_000)
	if !strings.HasPrefix(got, "Warning: truncated output (original token count: 42000)\n"+marker+"\n\n") {
		t.Errorf("got %q", got)
	}
	if n := strings.Count(got, marker); n != 1 {
		t.Errorf("the marker %d times", n)
	}
	if cut.Of != 42_000 || cut.Lines != 0 {
		t.Errorf("%+v, want 42,000 tokens, and lines nobody counted", cut)
	}
	// Not cut, but bytes were dropped before: the marker goes first if
	// the text lost it.
	if got, cut := render("remaining output", 123_456, excerpt.InTokens(100), 42_000); got != marker+"\nremaining output" || cut.Of != 42_000 {
		t.Errorf("got %q", got)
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

// TestTextFitsTheGate: with its header, and whatever was dropped before it was
// read, an answer is not so long that the history would cut it again (Lesson
// 91), however little the model keeps.
func TestTextFitsTheGate(t *testing.T) {
	line := "2031-05-06 07:00:00 INFO order=48213 status=ok\n"
	for _, omitted := range []int{0, 1, 3_000_000_000} {
		o := Output{ChunkID: "3f9a1c", Wall: 299_999 * time.Millisecond, SessionID: 99_999, OriginalTokens: 1_500_000_000,
			text: strings.Repeat(line, 2000), omitted: omitted}
		for limit := int64(1); limit < 60_000; limit += 1 + limit/3 {
			for _, policy := range []models.TruncationPolicy{{Mode: models.Tokens, Limit: limit}, {Mode: models.Bytes, Limit: limit}} {
				for _, asked := range []int{0, 7, 900, 1 << 30} {
					s, cut := o.Read(asked, policy)
					if !excerpt.Fits(s, excerpt.Gate(policy)) {
						t.Fatalf("%d bytes dropped, %v, asked for %d: %d tokens, %d bytes: %.400q", omitted, policy, asked, excerpt.Tokens(s), len(s), s)
					}
					if (cut.Of > 0) != (omitted > 0 || strings.Contains(s, "truncated…")) {
						t.Fatalf("%d bytes dropped, %v, asked for %d: the client is told %+v", omitted, policy, asked, cut)
					}
				}
			}
		}
	}
}
