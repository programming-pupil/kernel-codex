package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
)

// ViewImage is view_image: it shows the model an image file. A command can
// only print one, as bytes the model reads as text; here the result is the
// picture (codexapi.ImagePart). Below root, and nowhere else, as ReadFile;
// with a nil root, any file the program may read, a relative path taken
// from the turn's directory: for a model that has exec_command, which
// could copy a file anywhere it may be read. It only reads, so its calls
// may run alongside others. Lesson 59.
//
// The picture goes back as it is in the file: the session makes it small
// enough and says that it did (tools.Turn.Images). But it is made ready
// here already, once: a file that is no picture is an error the model can
// act on, and the work is done in the call's own goroutine, for the
// session to find in the cache. Codex's handler does the first
// (core/src/tools/handlers/view_image.rs), with one answer for all that
// can be wrong with a file: "unable to process image: invalid or
// unsupported image data". This one says what the file is instead.
func ViewImage(root *os.Root) Tool { return Parallel(Free(viewImage{root})) }

type viewImage struct{ root *os.Root }

// The description is Codex's, word for word (view_image_spec.rs). There
// is no detail to ask for: a picture is sent as big as the model takes it,
// as with Codex's unified_image_budget.
var viewImageSpec = codexapi.Tool{
	Type: "function", Name: "view_image", Strict: false,
	Description: "View a local image file from the filesystem when visual inspection is needed. Use this for images already available on disk.",
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"path":{"type":"string","description":"Local filesystem path to an image file."}` +
		`},"required":["path"],"additionalProperties":false}`),
	OutputSchema: json.RawMessage(pictureSchema), // Lesson 70
}

func (viewImage) Spec() codexapi.Tool { return viewImageSpec }

func (v viewImage) Handle(ctx context.Context, call Call) (string, error) {
	r, err := v.HandleParts(ctx, call)
	return r.String(), err
}

func (v viewImage) HandleParts(_ context.Context, call Call) (codexapi.Result, error) {
	var none codexapi.Result
	budget := call.Turn.Images
	if budget == (images.Budget{}) {
		return none, errors.New("view_image is not allowed because " + cmp.Or(call.Turn.NoImages, "you do not support image inputs"))
	}
	var args pathArgs
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return none, err
	}
	b, err := v.readFor(call.Turn, args.Path)
	if err != nil {
		return none, err
	}
	if _, err := images.Prepare(b, budget); err != nil {
		return none, fmt.Errorf("unable to process image: %w", err)
	}
	return codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(images.FileURL(b))}}, nil
}

// readFor returns the file at path as a call in turn may read it. The
// pictures kcodex made in this session it may read wherever they are kept,
// below root or not: the model has had them already. Lesson 69.
func (v viewImage) readFor(turn Turn, path string) ([]byte, error) {
	if rel, ok := below(turn.Pictures, path); ok && v.root != nil {
		dir, err := os.OpenRoot(turn.Pictures)
		if err != nil {
			return nil, fmt.Errorf("unable to locate image at `%s`: %w", path, reason(err))
		}
		defer dir.Close()
		return viewImage{dir}.read(rel, "")
	}
	return v.read(path, turn.Cwd)
}

// IsPicture says whether there is a file at path where view_image, called in turn, would
// look for it. One that keeps to a directory of its own (root) may refuse it still, and
// says so. Lesson 100.
func IsPicture(turn Turn, path string) bool {
	if _, ok := below(turn.Pictures, path); !ok {
		path = within(turn.Cwd, path)
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// below is path as it is called from dir, if it is in it by its name; that
// it stays there, links and all, is for an os.Root to see to.
func below(dir, path string) (rel string, ok bool) {
	if dir == "" {
		return "", false
	}
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

// read returns the file at path. It looks before it opens: opening a named
// pipe waits for someone to write to it, for good.
func (v viewImage) read(path, cwd string) ([]byte, error) {
	stat, open := os.Stat, os.Open
	if v.root != nil {
		stat, open = v.root.Stat, v.root.Open
	} else {
		path = within(cwd, path)
	}
	info, err := stat(path)
	if err != nil {
		return nil, fmt.Errorf("unable to locate image at `%s`: %w", path, reason(err))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("image path `%s` is not a file", path)
	}
	if info.Size() > images.MaxFileBytes {
		return nil, fmt.Errorf("unable to process image: %w: the file has %d bytes, more than %d", images.ErrTooLarge, info.Size(), images.MaxFileBytes)
	}
	f, err := open(path)
	if err != nil {
		return nil, fmt.Errorf("unable to read image at `%s`: %w", path, reason(err))
	}
	defer f.Close()
	// It may have grown since: one byte past the limit is enough to tell.
	b, err := io.ReadAll(io.LimitReader(f, images.MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("unable to read image at `%s`: %w", path, reason(err))
	}
	return b, nil
}

// reason is err without the operation and the path package os put before
// it: the message has them.
func reason(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}
