package tools

import (
	"context"
	_ "embed" // the tool's description and schema
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/images"
)

// Lesson 69: a tool that has a picture made. To the model it is a tool as
// any other; what it does is ask another model, one that draws.

// The name of image_gen.imagegen, in two: the namespace, and the function
// in it.
const (
	ImageGenNamespace = "image_gen"
	ImageGenName      = "imagegen"
)

// MaxEdited is how many pictures one call may change, or put together:
// Codex's MAX_EDIT_IMAGES.
const MaxEdited = 5

// IsImageGen says whether the tool called name, in namespace, is
// image_gen.imagegen.
func IsImageGen(namespace, name string) bool {
	return namespace == ImageGenNamespace && name == ImageGenName
}

// Drawing is a picture to be made: what it shows, or, with pictures to
// change in From, what to change in them.
type Drawing struct {
	Prompt      string
	Transparent bool
	From        []Picture
}

// Picture is a picture that is there already.
type Picture struct {
	URL string // a data URL (images.DataURL)
	// Path is where the model was told the file is; "": it has none, or
	// nobody said.
	Path string
	// By says where it comes from, to end "an image …" with: "the user sent".
	By string
}

// String names the picture, for the model and for the user.
func (p Picture) String() string {
	if p.Path != "" {
		return fmt.Sprintf("%q", p.Path)
	}
	by := p.By
	if by != "" {
		by = " " + by
	}
	if w, h, ok := images.Size(p.URL); ok {
		return fmt.Sprintf("an image%s (%dx%d), which has no file", by, w, h)
	}
	return "an image" + by + ", which has no file"
}

// Drawn is a picture that was made: the file, and where it was saved; if
// it was not, Path is "" and NotSaved says why.
type Drawn struct {
	Image    []byte
	Path     string
	NotSaved error
}

// ImageGenArgs are the arguments of imagegen.
type ImageGenArgs struct {
	Prompt      string   `json:"prompt"`
	Transparent bool     `json:"transparent_background"`
	Paths       []string `json:"referenced_image_paths"`
	Last        int      `json:"num_last_images_to_include"`
}

// ImageGen is image_gen.imagegen: it asks the turn for a picture
// (Turn.Draw), and returns it, with the path of the file. root is what
// ViewImage's is: with one, pictures to change are read below it, or among
// the ones made in this session, and nowhere else.
//
// Its calls may run alongside others: they change nothing another could
// see, and three pictures asked for in one reply are there when the
// slowest is. (Codex's run one after the other.) And a call is waited for
// when the turn is stopped (FinishOnCancel): it returns at once, and says
// what the user may have to pay for.
//
// Codex's is an extension (ext/image-generation/src/tool.rs).
func ImageGen(root *os.Root) Tool {
	return Namespaced(ImageGenNamespace, "Tools in the image_gen namespace.", FinishOnCancel(Parallel(imageGen{viewImage{root}})))[0]
}

type imageGen struct{ files viewImage }

// The schema is Codex's; the description is after Codex's: see
// codex/README.md. The API refuses the name with another schema.
var (
	//go:embed codex/imagegen_description.md
	imageGenDescription string
	//go:embed codex/imagegen_schema.json
	imageGenSchema []byte

	imageGenSpec = codexapi.Tool{
		Type: "function", Name: ImageGenName, Strict: false,
		Description: strings.TrimSpace(imageGenDescription), Parameters: oneLine(imageGenSchema),
		OutputSchema: json.RawMessage(pictureSchema), // Lesson 70
	}
)

func (imageGen) Spec() codexapi.Tool { return imageGenSpec }

func (g imageGen) Handle(ctx context.Context, call Call) (string, error) {
	r, err := g.HandleParts(ctx, call)
	return r.String(), err
}

func (g imageGen) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var none codexapi.Result
	turn := call.Turn
	if turn.Draw == nil {
		return none, errors.New("there is no image generation in this session")
	}
	var args ImageGenArgs
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return none, err
	}
	if strings.TrimSpace(args.Prompt) == "" {
		return none, errors.New("the prompt is empty: say what the image shows, or what to change")
	}
	from, err := g.sources(turn, args)
	if err != nil {
		return none, err
	}
	d, err := turn.Draw(ctx, call.ID, Drawing{Prompt: args.Prompt, Transparent: args.Transparent, From: from})
	if err != nil {
		return none, err
	}
	return codexapi.Result{Parts: []codexapi.ContentPart{
		codexapi.ImagePart(images.FileURL(images.Light(d.Image))), codexapi.TextPart(d.describe(from))}}, nil
}

// sources are the pictures the call wants changed. Everything that can be
// wrong with them is found out here, before the request that costs money.
func (g imageGen) sources(turn Turn, args ImageGenArgs) ([]Picture, error) {
	switch {
	case len(args.Paths) > 0 && args.Last != 0:
		return nil, errors.New("provide only one of `referenced_image_paths` or `num_last_images_to_include`")
	case len(args.Paths) > MaxEdited || args.Last > MaxEdited:
		return nil, fmt.Errorf("at most %d images can be changed at a time", MaxEdited)
	case args.Last < 0:
		return nil, errors.New("`num_last_images_to_include` cannot be less than 1")
	case args.Last > 0:
		return g.last(turn, args.Last)
	}
	var from []Picture
	for _, path := range args.Paths {
		b, err := g.read(turn, path)
		if err != nil {
			return nil, err
		}
		p, err := images.Prepare(b, images.Original)
		if err != nil {
			return nil, fmt.Errorf("unable to process image at `%s`: %w", path, err)
		}
		from = append(from, Picture{URL: images.DataURL(p.MIME, p.Bytes), Path: path})
	}
	return from, nil
}

// read is the file at path. Below root it may be given in full: that is how
// the model knows many a picture, one the user sent as the session was
// resumed, say. (view_image does without, and says so.)
func (g imageGen) read(turn Turn, path string) ([]byte, error) {
	if root := g.files.root; root != nil {
		if dir, err := filepath.Abs(root.Name()); err == nil {
			if rel, ok := below(dir, path); ok {
				path = rel
			}
		}
	}
	return g.files.readFor(turn, path)
}

// last are the last n pictures of the conversation. A number says less
// than it seems to: whatever was shown since has moved the picture that
// was meant. Told to turn a mug blue that it had made before the user sent
// a screenshot, gpt-6-luna asked for the last 1 each time, three of three,
// also where it had the mug's path and was told to use it; and from the
// screenshot and the words "change only the mug", the server makes a mug,
// blue, on a table, that is not the user's. Nothing fails.
//
// So where a path would do, nothing else does: if every picture the
// number takes in has a file that can be read, there is no request, and
// the model gets the list to choose from. (Codex tells the model to use
// the path, and does not check.) With one among them that has none, the
// number is all there is.
func (g imageGen) last(turn Turn, n int) ([]Picture, error) {
	var shown []Picture
	if turn.Shown != nil {
		shown = turn.Shown()
	}
	if n > len(shown) {
		return nil, fmt.Errorf("requested the last %d conversation images, but only %d were available", n, len(shown))
	}
	recent := slices.Clone(shown[max(0, len(shown)-MaxEdited):])
	slices.Reverse(recent)
	for i := range recent {
		if p := &recent[i]; p.Path != "" {
			if _, err := g.read(turn, p.Path); err != nil {
				p.Path = "" // gone, or out of reach: the model cannot name it
			}
		}
	}
	from := recent[:n]
	if slices.ContainsFunc(from, func(p Picture) bool { return p.Path == "" }) {
		from = slices.Clone(from)
		slices.Reverse(from) // oldest first, as the model saw them
		return from, nil
	}
	var b strings.Builder
	b.WriteString("nothing was drawn, and nothing was paid for: these images have a path, so say which one you mean by its path, in `referenced_image_paths`. " +
		"The last images of the conversation, the newest first:")
	for i, p := range recent {
		by := ""
		if p.Path != "" && p.By != "" {
			by = ", " + p.By
		}
		fmt.Fprintf(&b, "\n%d. %s%s", i+1, p, by)
	}
	return nil, errors.New(b.String())
}

// describe is what the model reads after the picture. The path is quoted
// as Go does it, for SavedPath to read.
func (d Drawn) describe(from []Picture) string {
	var made string
	if len(from) > 0 {
		names := make([]string, len(from))
		for i, p := range from {
			names[i] = p.String()
		}
		made = "It was made from " + strings.Join(names, " and ") + ". "
	}
	switch {
	case d.Path != "":
		return fmt.Sprintf("%s%q. %sTo change this image later, give this path in `referenced_image_paths`. "+
			"To use it in a project, copy it there and leave this one where it is.", savedTo, d.Path, made)
	case errors.Is(d.NotSaved, imagegen.ErrNoDir):
		return "The image is in this conversation only: " + d.NotSaved.Error() + ". " + made
	}
	return fmt.Sprintf("The image could not be saved (%v): it is in this conversation only. %s"+
		"Do not draw it again for that, it would be paid for again: tell the user.", d.NotSaved, made)
}

// savedTo starts what the model reads of a picture that was saved.
const savedTo = "Saved to "

// SavedPath is the path in what imagegen said of a picture; "" if it was
// not saved.
func SavedPath(said string) string {
	quoted, ok := strings.CutPrefix(said, savedTo)
	if !ok {
		return ""
	}
	quoted, err := strconv.QuotedPrefix(quoted)
	if err != nil {
		return ""
	}
	path, _ := strconv.Unquote(quoted) // it is quoted: QuotedPrefix says so
	return path
}
