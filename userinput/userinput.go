// Package userinput is what a user says to the model when it is more than
// a string: words, and pictures, in the order the model is to read them.
// Lesson 60.
//
// Load reads the files among them and checks every picture, before
// anything is sent; Message makes the item of the conversation. Codex's
// counterparts are UserInput (protocol/src/user_input.rs) and the crate
// user-input.
package userinput

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/images"
)

// MaxTextChars is how many characters the words of one Input may have:
// 1 Mi, Codex's MAX_USER_INPUT_TEXT_CHARS. No model reads as many.
const MaxTextChars = 1 << 20

// ErrTooLong is wrapped by the error of an Input with more words than
// MaxTextChars allows.
var ErrTooLong = errors.New("too long")

// Input is what the user says, part by part.
type Input []Part

// Part is one of: words (Text), a picture in a file (Path), a picture the
// client has in memory (Image); or it is not what the user says, but what the
// program brings with it (Context). Make one with Text, File, Image or Context.
// Codex's
// UserInput has the same three, and more: a picture by its URL, sound, a
// skill, a mention.
type Part struct {
	Text string
	// Path is the picture's file, as the model is told of it.
	Path string
	// Image is what the file holds: PNG, JPEG or GIF. With Path, it is nil
	// till Load has read it.
	Image []byte
	// Context, if set, is what the program brings. It is no part of the
	// message (Message leaves it out): it goes before it, by itself, wherever
	// in the Input it stands. Lesson 82.
	Context *hostcontext.Context
}

// Text is words.
func Text(s string) Part { return Part{Text: s} }

// File is the picture in the file at path. Whoever makes it need not read
// it: Load does.
func File(path string) Part { return Part{Path: path} }

// Image is the picture file holds: the bytes of a PNG, JPEG or GIF file.
func Image(file []byte) Part {
	if file == nil {
		file = []byte{} // still a picture, which Load refuses: not an empty text
	}
	return Part{Image: file}
}

// Context is what the program brings with what the user says.
func Context(c hostcontext.Context) Part { return Part{Context: &c} }

// Contexts are what the program brings, in order; an error if it cannot be
// told as it is (hostcontext.Check).
func (in Input) Contexts() ([]hostcontext.Context, error) {
	var cs []hostcontext.Context
	for _, p := range in {
		if p.Context != nil {
			cs = append(cs, *p.Context)
		}
	}
	return cs, hostcontext.Check(cs)
}

func (p Part) isPicture() bool { return p.Path != "" || p.Image != nil }

// Words is an Input of nothing but words.
func Words(s string) Input { return Input{Text(s)} }

// Pictures is how many pictures are in in.
func (in Input) Pictures() int {
	n := 0
	for _, p := range in {
		if p.isPicture() {
			n++
		}
	}
	return n
}

// Load returns in with the files read: from then on it needs nothing from
// the disk, and the file may change or go. It is an error if one cannot be
// read, or holds no picture that can be sent, or if the words are too
// many: then nothing should be sent, and the user is told, who is there to
// give another. (Codex tells the model instead, in the message: "Codex
// could not read the local image at …", and sends it.) b is how big the
// model takes a picture: what checking it makes is kept, and is ready when
// the session records the message (images.Prepare).
func (in Input) Load(b images.Budget) (Input, error) {
	chars := 0
	for _, p := range in {
		chars += utf8.RuneCountInString(p.Text)
	}
	if chars > MaxTextChars {
		return nil, fmt.Errorf("the message is %w: %d characters, more than %d", ErrTooLong, chars, MaxTextChars)
	}
	out := make(Input, len(in))
	for i, p := range in {
		if p.isPicture() {
			if p.Image == nil {
				file, err := readFile(p.Path)
				if err != nil {
					return nil, fmt.Errorf("attach image: %w", err)
				}
				p.Image = file
			}
			if _, err := images.Prepare(p.Image, b); err != nil {
				what := "image"
				if p.Path != "" {
					what += " " + p.Path
				}
				return nil, fmt.Errorf("attach %s: %w", what, err)
			}
		}
		out[i] = p
	}
	return out, nil
}

// readFile reads the file at path. It looks before it opens: opening a
// named pipe waits for someone to write to it.
func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	if info.Size() > images.MaxFileBytes {
		return nil, fmt.Errorf("%s is %w: %d bytes, more than %d", path, images.ErrTooLarge, info.Size(), images.MaxFileBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, images.MaxFileBytes+1)) // it may have grown: Prepare refuses one byte more
}

// Message is in as an item of the conversation, for in as Load returned
// it. An empty text is left out; if nothing is left, the item has no
// Content: the user said nothing.
//
// Each picture goes between two labels:
//
//	<image name=[Image #1] path="chart.png">
//	(the picture)
//	</image>
//
// The API takes a picture without a name, and "the model doesn't process
// original file names": with two of them, the model has no word for
// either, and cannot tell which file to change. The number counts the
// message's pictures, from 1. Codex labels the pictures it reads from
// files the same way, and leaves one given as bytes bare.
//
// Each part has its note (Lesson 87): the words and the pictures are the
// user's, whatever the words look like, and the labels are not. Codex notes
// the labels as the user's words.
func (in Input) Message() codexapi.Item {
	it := codexapi.Item{Type: "message", Role: "user"}
	n := 0
	add := func(p codexapi.ContentPart, kind, by string) {
		it.Content = append(it.Content, p)
		it.Notes = append(it.Notes, codexapi.Note{Kind: kind, By: codexapi.Author{Type: by}})
	}
	for _, p := range in {
		switch {
		case p.isPicture():
			n++
			add(codexapi.TextPart(openLabel(n, p.Path)), fragment.ImageLabel, codexapi.ByHarness)
			add(codexapi.ImagePart(images.FileURL(p.Image)), codexapi.UserImage, codexapi.ByUser)
			add(codexapi.TextPart(closeLabel), fragment.ImageLabel, codexapi.ByHarness)
		case p.Text != "":
			add(codexapi.TextPart(p.Text), codexapi.UserText, codexapi.ByUser)
		}
	}
	return it
}

const (
	openPrefix = "<image name="
	closeLabel = "</image>"
)

// Name is what the n-th picture of a message is called, from 1.
func Name(n int) string { return fmt.Sprintf("[Image #%d]", n) }

// openLabel quotes the path as Go does: a file may be called anything, and
// a name with a quote or a new line in it must not end the label. (Codex
// writes it as it is.)
func openLabel(n int, path string) string {
	if path == "" {
		return openPrefix + Name(n) + ">"
	}
	return fmt.Sprintf("%s%s path=%q>", openPrefix, Name(n), path)
}

// LabelPath is the path in the label a picture has before it; "" if p is no
// such label, or has no path. Lesson 69.
func LabelPath(p codexapi.ContentPart) string {
	if !isOpen(p) {
		return ""
	}
	_, quoted, ok := strings.Cut(p.Text, "] path=")
	if !ok {
		return ""
	}
	path, _ := strconv.Unquote(strings.TrimSuffix(quoted, ">")) // "" if it is not quoted
	return path
}

func isOpen(p codexapi.ContentPart) bool {
	return p.Type == "input_text" && strings.HasPrefix(p.Text, openPrefix) && strings.HasSuffix(p.Text, ">")
}

func isClose(p codexapi.ContentPart) bool { return p.Type == "input_text" && p.Text == closeLabel }

// Said is what a person said in the content of a message that has no notes, and
// how many pictures came with it (SaidIn is for one that may have them): not
// the labels, nor what stands between them, a line on a picture's size say. A
// title is made of it, and a search looks in it. What tells a label from words
// that look like one is where it stands, not what it says: a picture right
// after it, and the closing one at most one part further. Codex's user_input_parts
// (core/src/event_mapping.rs) goes by what is next to it too. Replies to
// the model's questions are said as a person reads them, each under its
// question (ask.Quote), not in the JSON that carries them (Lesson 62). What
// kcodex wrote in the user's place is nobody's words (Lesson 80).
func Said(content []codexapi.ContentPart) (words []string, pictures int) {
	if ByKcodex(content) {
		return nil, 0
	}
	return said(content)
}

func said(content []codexapi.ContentPart) (words []string, pictures int) {
	for i := 0; i < len(content); i++ {
		p := content[i]
		if end := labelled(content[i:]); end > 0 {
			pictures++
			i += end
			continue
		}
		switch p.Type {
		case "input_image":
			pictures++
		case "input_text", "output_text":
			words = append(words, asRead(p.Text))
		}
	}
	return words, pictures
}

// asRead is text as a person reads it. Lesson 62.
func asRead(text string) string {
	if rs, ok := ask.ParseMessage(text); ok {
		return ask.Quote(rs)
	}
	return text
}

// ByKcodex says whether the content of a user's message that has no notes looks
// like what kcodex wrote in their place: that they stopped a turn, that a
// command of theirs ran, where they work, which rules hold there; or what the
// program brought with their words (Lesson 82). They said none of it. With the
// first thing they did say a session has its title.
func ByKcodex(content []codexapi.ContentPart) bool {
	if len(content) != 1 || content[0].Type != "input_text" {
		return false
	}
	by := []fragment.Kind{fragment.TurnAborted, fragment.UserShell, fragment.EnvironmentContext, fragment.AgentsMD}
	return fragment.IsExternal(content[0].Text) || slices.ContainsFunc(by, func(k fragment.Kind) bool {
		_, ok := fragment.Body(k, content[0].Text)
		return ok
	})
}

// Replies is what the content of a message answers, if it is the user's
// replies to questions the model did not wait for, and nothing else: false
// for any other message. Lesson 62.
func Replies(content []codexapi.ContentPart) ([]ask.Reply, bool) {
	if len(content) != 1 || content[0].Type != "input_text" {
		return nil, false
	}
	return ask.ParseMessage(content[0].Text)
}

// labelled is where the closing label of the picture content starts with
// is; 0 if it starts with no labelled picture.
func labelled(content []codexapi.ContentPart) int {
	if len(content) < 3 || !isOpen(content[0]) || content[1].Type != "input_image" {
		return 0
	}
	for end := 2; end < min(4, len(content)); end++ {
		if isClose(content[end]) {
			return end
		}
	}
	return 0
}
