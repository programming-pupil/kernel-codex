// Command draw has a model make a picture and then change it, and pays for
// none: the painter is a few lines of this program. Lesson 69 adds it.
//
// The model has image_gen.imagegen, as it would with OpenAI's Images API
// behind it, and cannot tell the difference: kcodex.Config.Drawer is who
// makes the pictures, and here that is painter, which knows how to draw
// one mug, and how to paint what is white in a picture in another color.
// That is enough to see all that is around the picture: where it is saved,
// which one is changed, what the model is told. Leave Drawer out, and the
// same program pays for each picture.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/draw
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const instructions = "你替用户画图、改图。画好以后用一句话说画了什么，回答简短。"

var questions = []string{"画一只白色的马克杯。", "把杯子换成蓝色，别的不动。", "一共画了几张，存在哪？"}

// colors are the ones painter has.
var colors = map[string]color.RGBA{
	"white": {250, 250, 247, 255}, "blue": {38, 98, 196, 255}, "red": {200, 52, 44, 255}, "green": {44, 140, 84, 255},
	"白": {250, 250, 247, 255}, "蓝": {38, 98, 196, 255}, "红": {200, 52, 44, 255}, "绿": {44, 140, 84, 255},
}

// painter makes the pictures.
type painter struct{ out io.Writer }

// DrawImage draws a mug, or, with a picture to change, paints what is white
// in it in the color of the prompt.
func (p painter) DrawImage(_ context.Context, req kcodex.ImageRequest) (*kcodex.ImageReply, error) {
	fmt.Fprintf(p.out, "  painter: %d image(s) in, %q\n", len(req.Images), req.Prompt)
	at, paint := -1, colors["white"]
	for name, c := range colors { // the first color named is the one wanted
		if i := strings.Index(strings.ToLower(req.Prompt), name); i >= 0 && (at < 0 || i < at) && (len(req.Images) == 0 || c != colors["white"]) {
			at, paint = i, c
		}
	}
	m := mug()
	if len(req.Images) > 0 {
		_, data, _ := strings.Cut(req.Images[0].ImageURL, ";base64,") // a data URL: the picture itself
		file, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return nil, err
		}
		if m, _, err = image.Decode(bytes.NewReader(file)); err != nil {
			return nil, err
		}
	}
	b := m.Bounds()
	painted := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.At(x, y)
			if r, g, b, _ := c.RGBA(); min(r, g, b) > 0xf000 {
				c = paint
			}
			painted.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, painted); err != nil {
		return nil, err
	}
	return &kcodex.ImageReply{Image: buf.Bytes(), Size: fmt.Sprintf("%dx%d", b.Dx(), b.Dy())}, nil
}

// mug is a white mug on a table.
func mug() image.Image {
	m := image.NewRGBA(image.Rect(0, 0, 320, 200))
	fill := func(c color.Color, x0, y0, x1, y1 int) {
		draw.Draw(m, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	wall := color.RGBA{222, 218, 208, 255}
	fill(wall, 0, 0, 320, 130)
	fill(color.RGBA{182, 134, 88, 255}, 0, 130, 320, 200)
	fill(colors["white"], 190, 60, 232, 130) // the handle
	fill(wall, 190, 74, 218, 116)
	fill(colors["white"], 100, 40, 200, 160)
	return m
}

func main() {
	name := flag.String("m", "gpt-6-luna", "model")
	dir := flag.String("dir", "", "directory for the pictures; a new one in the system's temporary directory if not set")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "draw: OPENAI_API_KEY is not set")
		os.Exit(2)
	}
	if *dir == "" {
		var err error
		if *dir, err = os.MkdirTemp("", "draw"); err != nil {
			fmt.Fprintln(os.Stderr, "draw:", err)
			os.Exit(1)
		}
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name}
	if err := run(context.Background(), cfg, *dir, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "draw:", err)
		os.Exit(1)
	}
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, dir string, out io.Writer) error {
	cfg.Instructions, cfg.Tools = instructions, []kcodex.Tool{kcodex.ImageGen(nil)}
	cfg.Drawer = painter{out}
	cfg.ImageGen = kcodex.ImageGenConfig{Dir: dir, MaxPerTurn: 3}
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	s := agent.Start(ctx)
	for _, q := range questions {
		fmt.Fprintln(out, "you:", q)
		res, err := s.Run(ctx, q, func(ev kcodex.Event) {
			if d, ok := ev.(kcodex.ImageDrawn); ok {
				fmt.Fprintf(out, "  saved: %s%s\n", d.Path, from(d.From))
			}
		})
		if err != nil {
			return errors.Join(err, s.Close())
		}
		fmt.Fprintln(out, "model:", res.LastMessage)
	}
	return s.Close()
}

func from(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return ", made from " + strings.Join(names, ", ")
}
