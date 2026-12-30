package unifiedexec

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/models"
)

// TestCapture: what fits goes through untouched, the line before it too.
// Without a policy, 10,000 tokens fit; with one, what it says.
func TestCapture(t *testing.T) {
	c := NewCapture()
	for _, p := range []string{"one\n", "two\n"} {
		if n, err := c.Write([]byte(p)); n != len(p) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if got := c.Cut("note\n", models.TruncationPolicy{}); got != "note\none\ntwo\n" {
		t.Errorf("Cut = %q, want all of it", got)
	}
	for _, tt := range []struct {
		policy models.TruncationPolicy
		marker string
	}{
		{models.TruncationPolicy{Mode: models.Tokens, Limit: 4}, "\n…2 tokens truncated…"},
		{models.TruncationPolicy{Mode: models.Bytes, Limit: 8}, "…5 chars truncated…"},
	} {
		want := "Warning: truncated output (original token count: 6)\nTotal output lines: 3\n\nnote" + tt.marker + "two\n"
		if got := c.Cut("note\n", tt.policy); got != want {
			t.Errorf("Cut to %d %s = %q, want %q", tt.policy.Limit, tt.policy.Mode, got, want)
		}
	}
}

// TestCaptureKeepsBothEnds: 3 MiB written, 1 MiB kept, half from the
// start and half from the end. Both the client and the model are told how
// much was dropped, and the model how much there was in all.
func TestCaptureKeepsBothEnds(t *testing.T) {
	c := NewCapture()
	line := strings.Repeat("x", 1023) + "\n"
	_, _ = c.Write([]byte("FIRST\n"))
	for range 3 << 10 {
		_, _ = c.Write([]byte(line))
	}
	_, _ = c.Write([]byte("LAST\n"))
	const marker = "... 2097163 bytes omitted ..."
	got := c.String()
	if len(got) != maxOutputBytes+len(marker)+2 || !strings.HasPrefix(got, "FIRST\n") || !strings.HasSuffix(got, "LAST\n") || !strings.Contains(got, marker) {
		t.Errorf("String: %d bytes, starts %q, ends %q; want 1 MiB, both ends, the marker", len(got), got[:10], got[len(got)-10:])
	}
	cut := c.Cut("", models.TruncationPolicy{Mode: models.Tokens, Limit: 100})
	if !strings.HasPrefix(cut, "Warning: truncated output (original token count: 786438)\n"+marker+"\n") || !strings.HasSuffix(cut, "LAST\n") || len(cut) > 600 {
		t.Errorf("Cut: %d bytes, %q", len(cut), cut[:min(len(cut), 200)])
	}
}
