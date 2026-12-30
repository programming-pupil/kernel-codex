// Package vt is a terminal's screen without the glass: what a program that
// fills the screen has drawn on it, as text. Lesson 94 starts it.
//
// An editor, a menu, top: such a program does not write lines one after the
// other. It goes to the third row and the fifth column, writes a word there, and
// goes elsewhere; what it wrote since a moment ago is a word and two numbers,
// and says nothing to who has not kept the rest of the screen in mind. A person
// has it before their eyes. So does the model, with this.
//
// A Terminal takes all that a command writes. What it writes in the ordinary
// way goes on as it came, to the byte: the packages after this one (wash) make
// of it what they did before. What it draws on the other screen, the one
// programs that fill it ask for ("\x1b[?1049h") and give back when they are
// done, stays here, and Look says how that looks now.
//
// It also does the two things a terminal does for a program besides showing what
// it writes. It answers it: a program asks where the cursor is, and may wait for
// seconds if nobody says so (Answers). And it knows which bytes an arrow key is,
// for that is up to the program (Keys).
//
// Codex has nothing like it: what a program draws goes to the model byte by
// byte, and the terminal is said to be a "dumb" one, on which most of these
// programs do not start, or make do without. Gemini CLI runs a whole terminal
// (@xterm/headless), for the user, who can type in it; its model types nothing.
package vt

import (
	"bytes"
	"io"
	"unicode/utf8"
)

// Terminal is a terminal. The zero value is none: New makes one. It is not safe
// for use by many goroutines.
type Terminal struct {
	out io.Writer // what comes while the main screen is on goes on there

	rows, cols int
	main, alt  page
	on         *page // the one to be seen
	at         place

	top, bottom int    // the rows that scroll: from top up to, not with, bottom
	tabs        []bool // by column
	insert      bool   // characters move over for new ones
	noWrap      bool   // the end of a row is the end
	origin      bool   // rows count from top
	hidden      bool   // the cursor is not shown
	appKeys     bool   // arrow keys are "\x1bOA", not "\x1b[A"
	painting    bool   // it said that it is in the middle of drawing
	last        rune   // the last character written, to be repeated
	wrote       int    // the row it is in
	sweep       uint64 // how often what was written went on in a row further up

	state  state
	held   []byte // what came of a code, as it came: not passed on yet
	params []byte // of the code under way, "?1;2" say
	kind   byte   // of the string under way: ']', 'P', ...
	text   []byte // and what is in it
	half   []byte // the start of a character

	answers []byte
}

// place is where the cursor is, and what it writes like: what a program can
// have kept, and get back.
type place struct {
	y, x   int
	full   bool // the last column is written: the next character goes to the next row
	look   look
	lines  [2]bool // whether the character sets G0 and G1 are the one with lines and corners
	set    int     // which of the two is in use
	origin bool    // only in what is kept
}

// page is one of the two screens.
type page struct {
	rows [][]cell
	kept place
}

// New returns a terminal of that size. What is written while no program fills
// the screen goes on to out, whose errors nobody hears of.
func New(rows, cols int, out io.Writer) *Terminal {
	t := &Terminal{out: out, rows: rows, cols: cols}
	t.reset()
	return t
}

func (t *Terminal) reset() {
	for _, p := range []*page{&t.main, &t.alt} {
		p.kept = place{}
		for _, row := range p.rows {
			clear(row)
		}
	}
	if t.main.rows == nil {
		t.main.fill(t.rows, t.cols)
	}
	t.on, t.at = &t.main, place{}
	t.tabs = make([]bool, t.cols)
	for x := 0; x < t.cols; x += 8 {
		t.tabs[x] = true
	}
	t.painting, t.last = false, 0
	t.soft()
}

// soft puts back how things are written, and leaves what is written: what a program
// sends before it starts, not to depend on what the last one left ("\x1b[!p").
func (t *Terminal) soft() {
	t.at.look, t.at.lines, t.at.set = look{}, [2]bool{}, 0
	t.on.kept = place{}
	t.top, t.bottom = 0, t.rows
	t.insert, t.noWrap, t.origin, t.hidden, t.appKeys = false, false, false, false, false
}

func (p *page) fill(rows, cols int) {
	p.rows = make([][]cell, rows)
	all := make([]cell, rows*cols)
	for y := range p.rows {
		p.rows[y] = all[y*cols : (y+1)*cols : (y+1)*cols]
	}
}

// Full says whether a program fills the screen now.
func (t *Terminal) Full() bool { return t.on == &t.alt }

// Painting says whether the program said that it is in the middle of drawing
// ("\x1b[?2026h"): what is on the screen now is half of it.
func (t *Terminal) Painting() bool { return t.painting }

// state is what the bytes that come next belong to.
type state int

const (
	ground  state = iota
	escape        // an ESC came
	inter         // "\x1b(": one more letter, or more like it
	csi           // "\x1b[": numbers, then a letter
	ignored       // the same, but it is none that is known: up to the letter
	str           // "\x1b]" and the like: up to BEL, or ST, "\x1b\\"
	strEnd        // in one of these, an ESC came
)

const (
	esc = '\x1b'
	bel = '\a'
	can = '\x18' // these two break off a code
	sub = '\x1a'

	longestCSI = 64
	longestStr = 4 << 10 // what is longer is a picture: it goes, all the same
)

// Write never fails. How what is written is cut into pieces makes no difference.
func (t *Terminal) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if t.state == ground {
			if k := plain(p); k > 0 {
				t.pass(p[:k])
				t.put(p[:k])
				p = p[k:]
				continue
			}
		}
		t.half = nil // half a character is none, if something else comes
		if p[0] >= utf8.RuneSelf && t.state >= escape && t.state <= ignored {
			t.release() // no code has these: it is broken off, and text comes
			t.state = ground
			continue
		}
		t.step(p[0])
		p = p[1:]
	}
	return n, nil
}

// plain is how many bytes at the start of p are text.
func plain(p []byte) int {
	for i, b := range p {
		if b < ' ' || b == 0x7f {
			return i
		}
	}
	return len(p)
}

// pass passes b on, if the main screen is on.
func (t *Terminal) pass(b []byte) {
	if t.on == &t.main {
		_, _ = t.out.Write(b)
	}
}

// Close says that no more comes: what looked like the start of a code goes on,
// too.
func (t *Terminal) Close() { t.release() }

func (t *Terminal) release() {
	if len(t.held) > 0 {
		t.pass(t.held)
		t.held = t.held[:0]
	}
}

// step takes b, which is not text, or comes in the middle of a code: Paul
// Williams' state machine (vt100.net/emu/dec_ansi_parser), which is how the
// terminals of DEC took them, and xterm does.
func (t *Terminal) step(b byte) {
	switch {
	case b == can || b == sub:
		t.held = append(t.held, b)
		t.release()
		t.state = ground
		return
	case b == esc && t.state != str && t.state != strEnd:
		t.release()
		t.held = append(t.held, b)
		t.state = escape
		return
	}
	switch t.state {
	case ground:
		t.pass([]byte{b})
		t.do(b)
	case escape, inter, csi, ignored:
		t.held = append(t.held, b)
		if b < ' ' { // it is done at once, and the code goes on
			t.do(b)
			return
		}
		t.code(b)
	case str:
		t.pass([]byte{b})
		switch b {
		case bel:
			t.said("\a")
		case esc:
			t.state = strEnd
		case '\n': // it has no end, then
			t.state = ground
			t.do(b)
		default:
			if len(t.text) < longestStr {
				t.text = append(t.text, b)
			}
		}
	case strEnd:
		if b == '\\' {
			t.pass([]byte{b})
			t.said("\x1b\\")
			return
		}
		t.state = escape // its ESC is passed on already
		t.step(b)
	}
}

// code takes one more character of a code.
func (t *Terminal) code(b byte) {
	switch t.state {
	case escape:
		switch {
		case b == '[':
			t.state, t.params = csi, t.params[:0]
			return
		case b == ']' || b == 'P' || b == '_' || b == '^' || b == 'X':
			t.release()
			t.state, t.kind, t.text = str, b, t.text[:0]
			return
		case b < '0':
			t.state, t.params = inter, append(t.params[:0], b)
			return
		}
		t.short(b)
	case inter:
		if b < '0' {
			if len(t.params) < longestCSI {
				t.params = append(t.params, b)
			}
			return
		}
		t.charset(b)
	case csi:
		if b < '@' {
			if t.params = append(t.params, b); len(t.params) > longestCSI {
				t.release()
				t.state = ignored
			}
			return
		}
		if b == 0x7f {
			return
		}
		was := t.on
		t.control(b)
		if was != t.on { // the change of screens is between the two of them and us
			t.held = t.held[:0]
		}
	case ignored:
		if b < '@' || b == 0x7f {
			t.release()
			return
		}
	}
	t.release()
	t.state = ground
}

// put writes text at the cursor.
func (t *Terminal) put(p []byte) {
	if len(t.half) > 0 {
		p = append(t.half, p...)
		t.half = nil
	}
	for len(p) > 0 {
		if b := p[0]; b < utf8.RuneSelf {
			t.char(rune(b))
			p = p[1:]
			continue
		}
		if !utf8.FullRune(p) {
			t.half = bytes.Clone(p)
			return
		}
		r, n := utf8.DecodeRune(p)
		t.char(r)
		p = p[n:]
	}
}
