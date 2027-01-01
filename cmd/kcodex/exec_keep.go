package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/config"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/remember"
)

// Lesson 116: yes, from now on. The user reads which rules that would keep, with a command that
// would run by each, and one that would not, before they say so; p is the key, as in Codex.

// keeps says so, or why there is no such yes.
func (p *execPrinter) keeps(r approval.Request) {
	if r.NoKeep != "" {
		fmt.Fprintln(p.w, p.style(`there is no "p", yes from now on: `+clip(inLine(r.NoKeep), aboutChars), dim))
	}
	if len(r.Keep) == 0 {
		return
	}
	fmt.Fprintln(p.w, p.style("p is for this project, from now on, and lets run whatever begins with", dim))
	for _, k := range r.Keep { // all of each: it is what they agree to
		line := "  " + p.style(inLine(remember.Line(k.Words)), yellow)
		var such []string
		if k.As != "" {
			such = append(such, "so "+inLine(k.As)+" too")
		}
		if k.Not != "" {
			such = append(such, "but not "+inLine(k.Not))
		}
		if len(such) > 0 {
			line += p.style("    "+strings.Join(such, ", "), dim)
		}
		fmt.Fprintln(p.w, line)
	}
	if slices.ContainsFunc(r.Keep, func(k remember.Offer) bool { return k.Project }) {
		fmt.Fprintln(p.w, p.style("  what that does is up to the files of the project: if they change, you are not asked again", dim))
	}
}

// owns says which of the files it changes kcodex itself goes by.
func (p *execPrinter) owns(r approval.Request) {
	p.files("%s says what kcodex may do, such as which commands run without a question: you are asked about it each time", r.Own, yellow)
}

// kept says where the rules are now that a yes from now on was about, and how to take them back.
func (p *execPrinter) kept(ev kc.ApprovalResolved) {
	fmt.Fprintln(p.w, p.style("kept in "+shortPath(ev.Kept, ev.Request.Home), dim))
	for _, k := range ev.Request.Keep {
		fmt.Fprintln(p.w, p.style("  to take it back: kcodex execpolicy remove "+inLine(remember.Line(k.Words)), dim))
	}
}

// remembers has ac keep what the user says yes to from now on, if there is a place for it.
func remembers(ac *kc.Config, said config.CommandRules) {
	if said.Saved != nil { // a nil *File is no nil Keeper
		ac.Remember = said.Saved
	}
}
