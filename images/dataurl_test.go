package images

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// TestDataURL: there and back, with the size read from the start alone.
func TestDataURL(t *testing.T) {
	b := pngOf(t, plain(320, 192, red))
	url := DataURL("image/png", b)
	if !strings.HasPrefix(url, "data:image/png;base64,iVBOR") {
		t.Errorf("the URL starts %q", url[:40])
	}
	if got, err := FromDataURL(url); err != nil || !bytes.Equal(got, b) {
		t.Errorf("back: %d bytes of %d, %v", len(got), len(b), err)
	}
	for _, u := range []string{url, strings.Replace(url, "data:image/png;base64", "DATA:image/png;charset=x;BASE64", 1), url[:120]} {
		if w, h, ok := Size(u); !ok || w != 320 || h != 192 {
			t.Errorf("%.40s…: size %dx%d, %v", u, w, h, ok)
		}
	}
	if s := Describe(url); !strings.HasPrefix(s, "PNG, 320x192, ") {
		t.Errorf("described as %q", s)
	}
	for _, u := range []string{"", "data:", "https://example.com/a.png", "data:image/png,abc", "data:image/png;base64", "data:image/png;base64,***"} {
		if _, err := FromDataURL(u); err == nil {
			t.Errorf("%q is taken for a data URL", u)
		}
		if _, _, ok := Size(u); ok {
			t.Errorf("%q has a size", u)
		}
	}
	if _, err := FromDataURL("data:image/png;base64," + strings.Repeat("A", (MaxFileBytes+9)/3*4)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a file too big: %v", err)
	}
}

func TestDescribe(t *testing.T) {
	for want, n := range map[string]int{"GIF, 999 bytes": 999, "GIF, 1.0 KB": 1000, "GIF, 2.5 MB": 2_500_000} {
		if got := Describe(DataURL("image/gif", make([]byte, n))); got != want {
			t.Errorf("%d bytes: %q, want %q", n, got, want)
		}
	}
}
