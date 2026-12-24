package imagegen

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Lesson 69: where a picture is kept. The model gives no path: a tool that
// writes where it is told is a second way to write files, and this one
// would have none of the first one's rules. It is told where the picture
// is, and copies it where it belongs as it copies any file.

// ErrNoDir is Save's error for a Config without a Dir.
var ErrNoDir = errors.New("this session saves no pictures")

// extensions are the files the Images API makes.
var extensions = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp"}

// Extension is what the name of file ends in; "" if it is no picture the
// Images API makes.
func Extension(file []byte) string { return extensions[http.DetectContentType(file)] }

// SessionDir is where the pictures of a session are; "" if c has no Dir.
func (c Config) SessionDir(session string) string {
	if c.Dir == "" {
		return ""
	}
	return filepath.Join(c.Dir, plainName(session))
}

// Save writes file, made for the call named call, into the session's
// directory, and returns where. It is a new file, always: if there is one
// of that name, which a server that numbers its calls from 1 again brings
// about, this one gets a number. (Codex writes over it.) A file that could
// not be written to its end is removed.
func (c Config) Save(session, call string, file []byte) (string, error) {
	dir := c.SessionDir(session)
	if dir == "" {
		return "", ErrNoDir
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name, ext := plainName(call), Extension(file)
	for n := 1; n <= 1000; n++ {
		path := filepath.Join(dir, name+ext)
		if n > 1 {
			path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", name, n, ext))
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(file)
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("%s has 1000 pictures called %s", dir, name)
}

// plainName is id as a file's name: the letters and digits of ASCII, "-"
// and "_", everything else a "_", and not too long. An id comes from the
// server: "../../.ssh/config" is one too.
func plainName(id string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, id)
	if name == "" {
		return "image"
	}
	return name[:min(len(name), 100)]
}
