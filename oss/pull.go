package oss

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// PullEvent is one line of a pull's progress: a JSON object Ollama sends
// as it goes (api.ProgressResponse), or the error that ends it. Lesson 28.
type PullEvent struct {
	// Status says what it is doing: "pulling manifest", "pulling
	// 6a8bce1e5c0a" (a layer), "verifying sha256 digest", "writing
	// manifest", "success".
	Status string `json:"status"`
	// Digest is the layer a line about one is about: "sha256:6a8b…".
	Digest string `json:"digest"`
	// Total is the layer's size in bytes, Completed how much of it is
	// here: 0 when the line leaves it out, as Ollama does with a 0.
	Total     int64 `json:"total"`
	Completed int64 `json:"completed"`
	// Error, if not "", is why the pull failed: the last line.
	Error string `json:"error"`
}

// Report hears what Ready does as it goes: a pull's progress, and what
// goes wrong without stopping it. Progress shows them on a terminal.
type Report interface {
	// Pull hears a line of model's pull, from Ollama.
	Pull(model string, e PullEvent)
	// Warn hears what went wrong without stopping Ready.
	Warn(msg string)
	// Output is where a command Ready runs writes: lms, as it downloads
	// for LM Studio (Lesson 28, step 3). nil: nowhere.
	Output() io.Writer
}

// Models are the models the server has, by name, from /api/tags.
func (o *Ollama) Models(ctx context.Context) ([]string, error) {
	resp, err := o.get(ctx, "/api/tags")
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("GET /api/tags: %s", resp.Status)
	}
	var body struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("GET /api/tags: %w", err)
	}
	var names []string
	for _, m := range body.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

// Pull has the server download model, and hands each line of its
// progress to on as it comes. It is done when a line says "success".
//
// Ollama answers 200 as soon as it starts, and a pull that fails after
// that fails in the stream: a last line {"error": "…"}, the status long
// sent. A misspelled name is one: "pulling manifest", then "pull model
// manifest: file does not exist". So the lines decide, not the status;
// and a stream that ends with no "success", the connection cut or Ollama
// stopped, failed too. Codex's words (pull_with_reporter).
//
// A line may be long: the error that ends a pull may hold a whole page
// the registry sent. It is read whole, however long; one that is not JSON
// is skipped, as Codex does (pull_model_stream).
func (o *Ollama) Pull(ctx context.Context, model string, on func(PullEvent)) error {
	body, _ := json.Marshal(map[string]any{"model": model, "stream": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.root+"/api/pull", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.http.Do(req)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("failed to start pull: HTTP %s%s", resp.Status, ollamaError(resp.Body))
	}
	r := bufio.NewReader(resp.Body)
	for {
		line, err := r.ReadBytes('\n')
		var e PullEvent
		if text := bytes.TrimSpace(line); len(text) > 0 && json.Unmarshal(text, &e) == nil {
			on(e)
			switch {
			case e.Error != "":
				return fmt.Errorf("pull failed: %s", e.Error)
			case e.Status == "success":
				return nil
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, io.EOF) {
				return errors.New("pull stream ended unexpectedly without success")
			}
			return fmt.Errorf("pull stream ended unexpectedly without success: %w", err)
		}
	}
}

// ollamaError is the error Ollama's reply says, {"error": "…"}, as ":
// …", or "".
func ollamaError(r io.Reader) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(r, 1<<16)).Decode(&body) != nil || body.Error == "" {
		return ""
	}
	return ": " + body.Error
}

// Ready gets the server ready for the session's requests, as Codex does
// (ensure_oss_provider_ready): it is there; it is new enough; it has the
// model, else it pulls it. Codex's comment says it pulls only the
// default model; its code pulls any, and so does this. Models it cannot
// list stop nothing: a warning to report, and the requests will tell.
func (o *Ollama) Ready(ctx context.Context, model string, report Report) error {
	if err := o.Probe(ctx); err != nil {
		return err
	}
	if err := o.CheckVersion(ctx); err != nil {
		return err
	}
	models, err := o.Models(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		report.Warn(fmt.Sprintf("could not list Ollama's models (%v): not pulling %s", err, model))
		return nil
	}
	if slices.Contains(models, model) {
		return nil
	}
	return o.Pull(ctx, model, func(e PullEvent) { report.Pull(model, e) })
}

// Progress shows a pull on W: one line per status, and the bytes here
// out of all, summed over the layers. On a terminal the line overwrites
// itself, as Codex's CliProgressReporter does; in a file or a pipe, a
// new line each tenth of the way. Its zero value shows nothing.
//
// All is what is known so far: Ollama gets the layers one by one, and a
// layer's size comes with its first line. So the sum grows as the pull
// goes, and the tenths count again from where a new layer leaves them.
type Progress struct {
	W        io.Writer
	Terminal bool

	layers  map[string]PullEvent // the last line about each layer
	inline  int                  // length of the line the cursor is on; 0: none
	tenths  int                  // tenths shown so far, off a terminal
	shown   string               // the last progress shown, off a terminal
	started bool
}

// Output is W, the line the cursor is on ended.
func (p *Progress) Output() io.Writer {
	if p.W == nil {
		return nil
	}
	p.end()
	return p.W
}

// Warn shows a warning on a line of its own.
func (p *Progress) Warn(msg string) {
	p.print("kcodex: warning: " + msg)
}

// Pull shows one line of model's pull.
func (p *Progress) Pull(model string, e PullEvent) {
	if p.W == nil {
		return
	}
	if !p.started {
		p.started = true
		p.print("kcodex: pulling " + model + " into Ollama")
	}
	switch {
	case e.Error != "":
		p.end() // the error itself is the caller's to say
	case e.Digest != "":
		if p.layers == nil {
			p.layers = map[string]PullEvent{}
		}
		_, known := p.layers[e.Digest]
		p.layers[e.Digest] = e
		var done, total int64
		for _, l := range p.layers {
			done, total = done+l.Completed, total+l.Total
		}
		if total == 0 {
			return
		}
		text := fmt.Sprintf("%.2f/%.2f GB (%.1f%%)", gb(done), gb(total), float64(done)*100/float64(total))
		t := int(done * 10 / total)
		switch {
		case p.Terminal:
			p.overwrite(text)
		case !known:
			p.tenths = t // a new layer: the sum grew
		case t > p.tenths && text != p.shown:
			p.tenths, p.shown = t, text
			p.print(text)
		}
	case e.Status == "pulling manifest":
		// says nothing the first line did not
	case e.Status == "success":
		p.print("pulled " + model)
	default:
		p.print(e.Status)
	}
}

// gb is n bytes in GB, as Codex counts them: 1024³.
func gb(n int64) float64 { return float64(n) / (1 << 30) }

// overwrite puts text where the line the cursor is on was, padded to
// cover all of it.
func (p *Progress) overwrite(text string) {
	pad := max(p.inline-len(text), 0)
	_, _ = fmt.Fprintf(p.W, "\r%s%s", text, strings.Repeat(" ", pad))
	p.inline = len(text)
}

// print shows text on a line of its own.
func (p *Progress) print(text string) {
	if p.W == nil {
		return
	}
	p.end()
	_, _ = fmt.Fprintln(p.W, text)
}

// end ends the line overwrite left the cursor on.
func (p *Progress) end() {
	if p.inline > 0 {
		_, _ = fmt.Fprintln(p.W)
		p.inline = 0
	}
}
