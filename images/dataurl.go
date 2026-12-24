package images

import (
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"net/http"
	"strings"
)

// A request holds a picture as a data URL: its kind, and its bytes in
// base64, which takes 4 characters for every 3 bytes.

// DataURL is b, a file of the kind mime, as a data URL.
func DataURL(mime string, b []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// FileURL is DataURL for a file of which only the bytes are known: they
// tell its kind.
func FileURL(b []byte) string { return DataURL(http.DetectContentType(b), b) }

// cut takes a data URL apart, its bytes still in base64.
func cut(url string) (mime, encoded string, ok bool) {
	if len(url) < 5 || !strings.EqualFold(url[:5], "data:") {
		return "", "", false
	}
	head, encoded, ok := strings.Cut(url[5:], ",")
	mime, params, _ := strings.Cut(head, ";")
	return mime, encoded, ok && strings.EqualFold(params[strings.LastIndex(params, ";")+1:], "base64")
}

// FromDataURL is the file a data URL holds. The kind it says is not
// returned: what the file is, its bytes say.
func FromDataURL(url string) ([]byte, error) {
	_, encoded, ok := cut(url)
	if !ok {
		return nil, errors.New("not a data URL in base64")
	}
	if n := base64.StdEncoding.DecodedLen(len(encoded)); n > MaxFileBytes+2 {
		return nil, fmt.Errorf("%w: the file has about %d bytes, more than %d", ErrTooLarge, n, MaxFileBytes)
	}
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("not base64: %w", err)
	}
	return b, nil
}

// Size is the size in pixels of the picture a data URL holds, read from
// the start of it: the picture is not decoded, nor the rest of the URL
// looked at. ok is false if it cannot be told.
func Size(url string) (w, h int, ok bool) {
	_, encoded, ok := cut(url)
	if !ok {
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
	return cfg.Width, cfg.Height, err == nil
}

// Describe says for people what a data URL holds: "PNG, 320x192, 5.9 KB".
func Describe(url string) string {
	mime, encoded, ok := cut(url)
	if !ok {
		return "not a data URL"
	}
	s := strings.ToUpper(strings.TrimPrefix(mime, "image/"))
	if w, h, ok := Size(url); ok {
		s += fmt.Sprintf(", %dx%d", w, h)
	}
	n := float64(len(strings.TrimRight(encoded, "="))) * 3 / 4
	switch {
	case n < 1000:
		return s + fmt.Sprintf(", %.0f bytes", n)
	case n < 1e6:
		return s + fmt.Sprintf(", %.1f KB", n/1e3)
	}
	return s + fmt.Sprintf(", %.1f MB", n/1e6)
}
