package excerpt

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Parts is Middle for a result of several parts (Lesson 59): the limit is for
// all its text together, and what is taken out is one piece, wherever its
// parts begin and end. A picture stays, and stays where it is: how much it
// takes has nothing to do with how long the text is, and package images saw to
// it. A part of which nothing is left goes, and the marker says how many did.
//
// Codex goes through them from the first, and once the limit is reached leaves
// out all that follow (truncate_function_output_items_with_policy): the last,
// where a tool says how it went, goes first. Here the end stays.
func Parts(parts []codexapi.ContentPart, l Limit) ([]codexapi.ContentPart, codexapi.Cut) {
	return partsSaying(parts, l, marker)
}

func partsSaying(parts []codexapi.ContentPart, l Limit, marker func(gone string, l Limit) string) ([]codexapi.ContentPart, codexapi.Cut) {
	s := text(parts)
	if Fits(s, l) {
		return parts, codexapi.Cut{}
	}
	start, end := middle(s, l)
	whole := func(from, to int) bool { return from > start && to <= end }
	each := func(f func(p codexapi.ContentPart, from, to int)) {
		at := 0
		for _, p := range parts {
			f(p, at, at+len(p.Text))
			at += len(p.Text)
		}
	}
	gone := 0
	each(func(p codexapi.ContentPart, from, to int) {
		if p.Text != "" && whole(from, to) {
			gone++
		}
	})
	mark := marker(s[start:end], l)
	if gone > 0 {
		mark += fmt.Sprintf("\n[omitted %d text items ...]", gone) // Codex's words
	}
	var out []codexapi.ContentPart
	each(func(p codexapi.ContentPart, from, to int) {
		switch {
		case p.Text == "" || to <= start || from >= end: // a picture has no text
			out = append(out, p)
		case whole(from, to):
		case from <= start: // the piece taken out starts here
			p.Text = s[from:start] + mark + s[min(end, to):to]
			out = append(out, p)
		default: // and ends here
			p.Text = s[end:to]
			out = append(out, p)
		}
	})
	return out, cutOut(s, start, end)
}

// WarnedParts is Warned for a result of several parts: the first of text says
// how much there was.
func WarnedParts(parts []codexapi.ContentPart, l Limit) ([]codexapi.ContentPart, codexapi.Cut) {
	out, cut := Parts(parts, l)
	if cut.Of == 0 {
		return parts, cut
	}
	for i := range out {
		if out[i].Type == textPart {
			out[i].Text = warning(text(parts)) + out[i].Text
			break
		}
	}
	return out, cut
}

// FitsParts says whether all the text in parts may stay.
func FitsParts(parts []codexapi.ContentPart, l Limit) bool { return Fits(text(parts), l) }

const textPart = "input_text"

// Text is all the text in parts, as it is measured and cut. Lesson 92.
func Text(parts []codexapi.ContentPart) string { return text(parts) }

// text is all the text in parts.
func text(parts []codexapi.ContentPart) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Type == textPart {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}
