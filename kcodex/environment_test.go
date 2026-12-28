package kcodex_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 80: what the model is told of where it works, and what of it again.

// wall is a clock that stands until a test moves it.
type wall struct{ at time.Time }

func (w *wall) Now() (time.Time, error) {
	if w.at.IsZero() {
		return time.Time{}, errors.New("the clock has stopped")
	}
	return w.at, nil
}
func (w *wall) Sleep(context.Context, time.Duration) error { return nil }

// evening is eleven at night in Tokyo, on 6 May 2031.
var evening = time.Date(2031, 5, 6, 14, 0, 0, 0, time.UTC)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// atShop is a Config whose sessions work in /Users/lin/shop, told so.
func atShop(t *testing.T, m kcodex.Model, w *wall) kcodex.Config {
	return kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", Cwd: "/Users/lin/shop",
		Shell: kcodex.Shell{Kind: "zsh", Path: "/bin/zsh"}, Clock: w,
		Environment: &kcodex.Environment{OS: "macOS", Zone: zone(t, "Asia/Tokyo")}}
}

// toldWhere is what a request tells of the environment, message by message,
// without the marks and the spaces; and what is said right after each.
func toldWhere(p model.Prompt) (says, before []string) {
	for i, it := range p.Input {
		if it.Type != "message" || it.Role != "user" || !strings.HasPrefix(it.Content[0].Text, "<environment_context>\n") {
			continue
		}
		var lines []string
		for _, l := range strings.Split(it.Content[0].Text, "\n") {
			if l = strings.TrimSpace(l); !strings.HasSuffix(l, "environment_context>") {
				lines = append(lines, l)
			}
		}
		next := "" // nothing: the request ends with it
		if i+1 < len(p.Input) {
			next = p.Input[i+1].Content[0].Text
		}
		says, before = append(says, strings.Join(lines, " ")), append(before, next)
	}
	return says, before
}

const shopThen = "<cwd>/Users/lin/shop</cwd> <shell>zsh</shell> <os>macOS</os> <current_date>2031-05-06</current_date> <timezone>Asia/Tokyo</timezone>"

// checkWhere fails the test unless the last request of m tells want of the
// environment, in so many messages.
func checkWhere(t *testing.T, m *modeltest.Model, when string, want ...string) {
	t.Helper()
	ps := m.Prompts()
	if got, _ := toldWhere(ps[len(ps)-1]); !slices.Equal(got, want) {
		t.Errorf("%s: told\n  %s\nwant\n  %s", when, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func say(t *testing.T, s *kcodex.Session, words string) {
	t.Helper()
	if _, err := s.Run(t.Context(), words, nil); err != nil {
		t.Fatal(err)
	}
}

// TestEnvironment: the model is told before the user's first words, after the
// instructions, and not again while nothing changes. A program that does not
// ask for it sends none of it.
func TestEnvironment(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。"))
	a, err := kcodex.New(atShop(t, m, &wall{evening}))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	say(t, s, "在吗")
	checkWhere(t, m, "the first turn", shopThen)
	if in := m.Prompts()[0].Input; len(in) != 3 || in[0].Role != "developer" || in[2].Content[0].Text != "在吗" {
		t.Errorf("the first request is %+v", in)
	}
	say(t, s, "还在吗")
	checkWhere(t, m, "the next", shopThen)

	m = modeltest.New(t, modeltest.Answer("在。"))
	cfg := atShop(t, m, &wall{evening})
	cfg.Environment = nil
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	quiet := a.Start(t.Context())
	defer quiet.Close()
	say(t, quiet, "在吗")
	checkWhere(t, m, "not asked for")
}
