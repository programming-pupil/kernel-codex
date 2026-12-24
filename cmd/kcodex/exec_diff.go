package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/turndiff"
)

// Lesson 57: what the turn changed, told once, as it ends. Codex's exec
// prints the diff each time it grows, all of it again: a turn of ten
// patches shows the first one's lines ten times.

// shownDiff is how many lines of a diff exec prints: about a screen. Of a
// longer one it prints none, and says so; the answer above it would be
// gone from the screen.
const shownDiff = 60

// changes says what the turn changed: the files, what the diff does not
// tell, and the diff itself if it is short. file is where the whole of it
// is, "" if nowhere.
func (p *execPrinter) changes(file string) {
	d := p.diff
	if d.Text == "" {
		return
	}
	fmt.Fprintln(p.w, p.style("changed", italic, magenta))
	for _, f := range d.Files {
		fmt.Fprintln(p.w, p.style(f.String(), bold))
	}
	for _, note := range d.Notes() {
		fmt.Fprintln(p.w, p.style("note: "+note, yellow))
	}
	lines := strings.Split(strings.TrimSuffix(d.Text, "\n"), "\n")
	if n := len(lines); n > shownDiff {
		where := "-diff FILE writes it to a file"
		if file != "" {
			where = "it is in " + file
		}
		fmt.Fprintln(p.w, p.style(fmt.Sprintf("the diff has %d lines: %s", n, where), dim))
		return
	}
	header := true // the lines above a file's first @@: "--- a/x" is no line that went
	for _, line := range lines {
		var code []string
		switch {
		case strings.HasPrefix(line, "diff --git "):
			header, code = true, []string{bold}
		case strings.HasPrefix(line, "@@ "):
			header, code = false, []string{cyan}
		case header:
			code = []string{dim}
		case strings.HasPrefix(line, "+"):
			code = []string{green}
		case strings.HasPrefix(line, "-"):
			code = []string{red}
		}
		if utf8.RuneCountInString(line) > 200 {
			line = string([]rune(line)[:200]) + "…"
		}
		fmt.Fprintln(p.w, p.style(line, code...))
	}
}

// writeDiff writes d to file, for git apply. A turn that changed nothing
// leaves an empty file, not that of the run before. The diff of a second
// turn of the same run goes after that of the first (more): git apply
// makes the changes one after another, those to the same file too, and
// git apply -R takes them back from the last. Lesson 62.
func writeDiff(file string, d turndiff.Diff, more bool) error {
	if file == "" {
		return nil
	}
	flag := os.O_TRUNC
	if more {
		flag = os.O_APPEND
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|flag, 0o666)
	if err != nil {
		return fmt.Errorf("-diff: %w", err)
	}
	_, err = f.WriteString(d.Text)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("-diff: %w", err)
	}
	return nil
}
