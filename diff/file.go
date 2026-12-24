package diff

import (
	"bytes"
	"crypto/sha1" // git's names for contents, not a secret
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Version is a file as it was at one time. nil: there was none.
type Version struct {
	Text string // what is in it; of a link, where it points
	Mode fs.FileMode
	// Binary says that Text is not there to show, for it is not UTF-8
	// text, or the file is larger than MaxText.
	Binary bool
	// ID is git's name for the contents, its blob id: the same contents,
	// the same id. "": they could not be read.
	ID string
}

// MaxText is the size up to which Read keeps what is in a file.
const MaxText = 10 << 20

// TextOf is the version of a file with this text in it.
func TextOf(text string, mode fs.FileMode) *Version {
	return &Version{Text: text, Mode: mode, ID: blobID(int64(len(text)), strings.NewReader(text))}
}

// Read reads the file at path as it is now; nil if there is none. A link
// is read, not followed. Of a file that cannot be read it returns what it
// knows, along with the error.
func Read(path string) (*Version, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return &Version{Binary: true}, err
	}
	v := &Version{Mode: info.Mode(), Binary: true}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		to, err := os.Readlink(path)
		if err != nil {
			return v, err
		}
		return TextOf(to, info.Mode()), nil
	case !info.Mode().IsRegular(): // a directory; a pipe, which would wait
		return v, errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return v, err
	}
	defer f.Close()
	if info.Size() > MaxText {
		v.ID = blobID(info.Size(), f)
		return v, nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return v, err
	}
	v.ID = blobID(int64(len(data)), bytes.NewReader(data))
	if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		v.Text, v.Binary = string(data), false
	}
	return v, nil
}

// Same says whether a and b are the same file to git: what is in it, and
// whether it may be run. A version nobody could read is like no other.
func Same(a, b *Version) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.ID != "" && mode(a.Mode) == mode(b.Mode)
}

// blobID is the name git gives a file's contents: the SHA-1 of "blob", the
// size, a zero byte and the contents. "" if they cannot be read to the
// end.
func blobID(size int64, r io.Reader) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", size)
	if n, err := io.Copy(h, r); err != nil || n != size {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// mode is what git keeps of a file's mode: a link, a file one may run, or
// any other.
func mode(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "120000"
	case m&0o100 != 0:
		return "100755"
	}
	return "100644"
}

// File is a file that changed: From is the old one's path, To the new
// one's, the same unless it was moved.
type File struct {
	From, To string
	Old, New *Version
}

// Git is the change as git diff --full-index shows it, which git apply
// takes, and git apply -R takes back; and how many lines came and went.
// The diff of a file git would call binary only says that it differs.
func (f File) Git() (text string, added, deleted int) {
	if o, n := f.Old, f.New; o != nil && n != nil && (mode(o.Mode) == "120000") != (mode(n.Mode) == "120000") {
		// A link became a file, or a file a link: one went, one came.
		gone, _, d := File{From: f.From, To: f.From, Old: o}.Git()
		came, a, _ := File{From: f.To, To: f.To, New: n}.Git()
		return gone + came, a, d
	}
	from, to := filepath.ToSlash(f.From), filepath.ToSlash(f.To)
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git %s %s\n", quote("a/"+from), quote("b/"+to))
	left, right := label("a/"+from), label("b/"+to)
	oldID, newID, both := zeroID, zeroID, ""
	switch {
	case f.Old == nil:
		fmt.Fprintf(&b, "new file mode %s\n", mode(f.New.Mode))
		left = "/dev/null"
	case f.New == nil:
		fmt.Fprintf(&b, "deleted file mode %s\n", mode(f.Old.Mode))
		right = "/dev/null"
	case mode(f.Old.Mode) != mode(f.New.Mode):
		fmt.Fprintf(&b, "old mode %s\nnew mode %s\n", mode(f.Old.Mode), mode(f.New.Mode))
	default:
		both = " " + mode(f.New.Mode)
	}
	var old, new string
	var binary bool
	if f.Old != nil {
		old, oldID, binary = f.Old.Text, f.Old.ID, f.Old.Binary
	}
	if f.New != nil {
		new, newID, binary = f.New.Text, f.New.ID, binary || f.New.Binary
	}
	var body string
	if !binary {
		body, added, deleted = hunks(old, new)
	}
	if from != to {
		fmt.Fprintf(&b, "similarity index %d%%\nrename from %s\nrename to %s\n", alike(old, new, deleted, added, oldID == newID), quote(from), quote(to))
	}
	if oldID == newID && oldID != "" {
		return b.String(), 0, 0 // a new name, or a new mode, and nothing else
	}
	if oldID != "" && newID != "" {
		fmt.Fprintf(&b, "index %s..%s%s\n", oldID, newID, both)
	}
	switch {
	case binary:
		fmt.Fprintf(&b, "Binary files %s and %s differ\n", strings.TrimSuffix(left, "\t"), strings.TrimSuffix(right, "\t"))
	case body != "":
		fmt.Fprintf(&b, "--- %s\n+++ %s\n%s", left, right, body)
	}
	return b.String(), added, deleted
}

// zeroID stands for the contents of a file that is not there.
const zeroID = "0000000000000000000000000000000000000000"

// alike is how much of the larger text is in both, in percent. git counts
// bytes, in its own way; this counts lines. git apply reads the number and
// does nothing with it.
func alike(old, new string, deleted, added int, same bool) int {
	if same {
		return 100
	}
	a, b := len(split(old)), len(split(new))
	if max(a, b) == 0 {
		return 0
	}
	return (a - deleted) * 100 / max(a, b)
}

// label is a path on a "---" or "+++" line: with a space in it, git puts a
// tab after it, so that who reads the line knows where the name ends.
func label(path string) string {
	q := quote(path)
	if q == path && strings.Contains(path, " ") {
		return path + "\t"
	}
	return q
}

// quote is a path the way git writes it: as it is, unless it has a
// character in it that would end the line or be taken for a quote. git
// writes 中文.txt as "\344\270\255…" too, unless core.quotePath is false;
// it reads both.
func quote(path string) string {
	if !strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r == '"' || r == '\\' || r == 0x7f }) {
		return path
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(path); i++ {
		switch c := path[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
