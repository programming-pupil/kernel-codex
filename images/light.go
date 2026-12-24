package images

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
)

// Lesson 69: a picture that a model made is a PNG, some ten times the size
// of a JPEG that looks the same. The user wants the file as it was made.
// The conversation does not: what is in it goes into the session's file,
// and over the wire with each request from there on, and costs the same
// number of tokens either way (Tokens goes by its size in pixels).

// Light is file as a conversation keeps it: a PNG as a JPEG, if that is
// smaller and loses no transparency. Any other file, or one that cannot be
// read, comes back as it is.
func Light(file []byte) []byte {
	if len(file) > MaxFileBytes || http.DetectContentType(file) != "image/png" {
		return file
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(file))
	if err != nil || decodedBytes(cfg) > maxDecodedBytes {
		return file
	}
	decoding.Lock()
	defer decoding.Unlock()
	m, _, err := image.Decode(bytes.NewReader(file))
	if err != nil {
		return file
	}
	if o, ok := m.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		return file
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, m, &jpeg.Options{Quality: jpegQuality}) != nil || out.Len() >= len(file) {
		return file
	}
	return out.Bytes()
}
