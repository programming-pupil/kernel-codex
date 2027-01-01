package worldstate_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// door says of a door whether it is open; it is told as a time is, there being
// no Kind of its own for it.
type door string

func (door) Kind() fragment.Kind { return fragment.CurrentTime }

func (d door) Say(told []string) string {
	if len(told) > 0 && told[len(told)-1] == string(d) {
		return ""
	}
	return string(d)
}

func note(s string) worldstate.Section {
	return worldstate.Standing(fragment.DeveloperInstructions, fragment.ForUser(s))
}

// texts are what items say, each with the role that says it.
func texts(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Role+" "+it.Content[0].Text)
	}
	return out
}

// TestWorldTell: each Section is told in its own voice, between its own marks,
// in the order given; those the model knows of are not, nor is a nil one.
func TestWorldTell(t *testing.T) {
	var items []codexapi.Item
	for i, tt := range []struct {
		world []worldstate.Section
		want  []string
	}{
		{nil, nil},
		{[]worldstate.Section{note(""), nil}, nil},
		{[]worldstate.Section{note("短一点"), nil, door("open")}, []string{
			"developer <developer_instructions>\n短一点\n</developer_instructions>",
			"developer <current_time_reminder>open</current_time_reminder>"}},
		{[]worldstate.Section{note("短一点"), door("open")}, nil},
		{[]worldstate.Section{note("短一点"), door("shut")}, []string{"developer <current_time_reminder>shut</current_time_reminder>"}},
		{[]worldstate.Section{door("open"), note("")}, []string{
			"developer <current_time_reminder>open</current_time_reminder>",
			"developer <developer_instructions>\nThe previously provided developer instructions no longer apply.\n</developer_instructions>"}},
	} {
		now := worldstate.Tell(items, tt.world...)
		if got := texts(now); !slices.Equal(got, tt.want) {
			t.Errorf("%d: told %q, want %q", i, got, tt.want)
		}
		items = append(append(items, now...), codexapi.UserMessage("好"))
	}
	if it, ok := worldstate.One(items, door("open")); ok {
		t.Errorf("told %+v again", it)
	}
	it, ok := worldstate.One(items, door("shut"))
	if k, _ := fragment.KindOf(it); !ok || k != fragment.CurrentTime {
		t.Errorf("told %+v, %t", it, ok)
	}
}

// TestWorldTellTwice: two Sections under one name would each tell the model
// that the other is wrong, before every request.
func TestWorldTellTwice(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("two sections under one name are told")
		}
	}()
	worldstate.Tell(nil, note("短一点"), note("长一点"))
}

// seats is a list that only ever grows: a model that was told of some is told of the
// others.
type seats []string

func (seats) Kind() fragment.Kind { return fragment.CommandSessions }

func (s seats) Say(told []string) string {
	return strings.Join(s[min(len(told), len(s)):], "、")
}

// TestWorldAfter: what may say only what is new says all of it once what it is to win
// over was said after it, and not before. Lesson 113.
func TestWorldAfter(t *testing.T) {
	var items []codexapi.Item
	for i, tt := range []struct {
		rules string
		seats seats
		want  []string
	}{
		{"短一点", seats{"窗边"}, []string{"短一点", "窗边"}},
		{"短一点", seats{"窗边"}, nil},
		{"短一点", seats{"窗边", "门口"}, []string{"门口"}},
		{"长一点", seats{"窗边", "门口"}, []string{"长一点", "窗边、门口"}},
		{"长一点", seats{"窗边", "门口"}, nil},
		{"短一点", seats{"窗边", "门口", "楼上"}, []string{"短一点", "窗边、门口、楼上"}},
		{"短一点", nil, nil},
	} {
		whole := strings.Join(tt.seats, "、")
		var got []string
		for _, it := range worldstate.Tell(items, note(tt.rules), worldstate.After(fragment.DeveloperInstructions, tt.seats, whole)) {
			k, _ := fragment.KindOf(it)
			for says := range fragment.Said([]codexapi.Item{it}, k) {
				got = append(got, strings.TrimPrefix(strings.TrimSpace(says), "These developer instructions replace all previously provided developer instructions.\n\n"))
			}
			items = append(items, it)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%d: told %q, want %q", i, got, tt.want)
		}
		items = append(items, codexapi.UserMessage("好"))
	}
}
