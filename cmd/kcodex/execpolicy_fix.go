package main

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rulereview"
)

// fix asks about each rule that kcodex wrote and could go, and each that it could add, and does it once all
// is said: who stops half-way has changed nothing.
func (r *ruleReview) fix(stdout, stderr io.Writer) int {
	s := r.sheet
	in := bufio.NewReader(stdin)
	var gone []*rulereview.Take
	var adds []*rulereview.Add
	stopped := false
	ask := func(question string) bool {
		for !stopped {
			fmt.Fprintf(stderr, "    %s [y/N/q]: ", question)
			answer, err := in.ReadString('\n')
			if answer = strings.ToLower(strings.TrimSpace(answer)); answer == "q" || err != nil { // half an answer is none
				stopped = true
				break
			}
			switch answer {
			case "y", "yes":
				return true
			case "", "n", "no":
				return false
			}
			fmt.Fprintln(stderr, "    y: yes; n, or nothing: no; q: change nothing at all")
		}
		return false
	}
	n := 0
	for _, t := range s.Take {
		if !t.Kept || stopped {
			continue
		}
		if n++; n == 1 {
			fmt.Fprintln(stdout, "\nNOW WHAT KCODEX CAN DO ITSELF")
		}
		r.take(stdout, t)
		if ask("take it out?") {
			gone = append(gone, t)
		}
	}
	for _, a := range s.Add {
		if stopped {
			break
		}
		if n++; n == 1 {
			fmt.Fprintln(stdout, "\nNOW WHAT KCODEX CAN DO ITSELF")
		}
		r.add(stdout, a)
		if ask("yes from now on?") {
			adds = append(adds, a)
		}
	}
	if n == 0 {
		fmt.Fprintln(stdout, "\nThere is nothing that kcodex can do itself.")
		return 0
	}
	if stopped || len(gone)+len(adds) == 0 {
		fmt.Fprintln(stdout, "\nNothing was changed.")
		return 0
	}
	var take [][]string
	for _, t := range gone {
		words, _ := t.Commands(1)
		take = append(take, words[0])
	}
	var add []remember.Counted
	for _, a := range adds {
		add = append(add, remember.Counted{Words: a.Words, Times: a.Times})
	}
	if err := r.saved.Swap(add, take); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	now, err := readReview(stderr, r.past) // as the next session will
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintf(stdout, "\n%d out, %d in: %s\n", len(gone), len(adds), shortPath(r.saved.Path(), r.cwd))
	r.questions(stdout, "With that", r.Again(r.Rules, now.Rules))
	if slices.ContainsFunc(gone, func(t *rulereview.Take) bool { return veiled(t.String()) != inLine(t.String()) }) {
		fmt.Fprintf(stdout, "What looks like a key is still in %s, for -undo: delete that file if it is one.\n", shortPath(remember.Before(r.saved.Path()), r.cwd))
	}
	fmt.Fprintln(stdout, "A session that is open goes by what was there as it began. kcodex execpolicy review -undo takes all of this back.")
	return 0
}

// undo puts the file back as it was before the last -fix.
func (r *ruleReview) undo(stdout, stderr io.Writer) int {
	before := r.saved.Rules()
	if err := r.saved.Undo(); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	after := r.saved.Rules()
	said := func(what string, all, other *execpolicy.Policy) {
		for _, one := range all.Rules {
			if !slices.ContainsFunc(other.Rules, func(o *execpolicy.Rule) bool { return o.String() == one.String() }) {
				fmt.Fprintf(stdout, "  %s  %s\n", what, veiled(one.String()))
			}
		}
	}
	fmt.Fprintln(stdout, shortPath(r.saved.Path(), r.cwd), "is as it was:")
	said("there again:", after, before)
	said("gone again: ", before, after)
	return 0
}
