package apitest_test

import (
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestSealedOnTheWire: the trigger goes out as the last item, and what comes back is read
// from the stream and goes back as it came, over HTTP and over a WebSocket; and the fake
// server holds a request to the real one's rules for it. Lesson 102.
func TestSealedOnTheWire(t *testing.T) {
	item := modeltest.Sealed("gpt-6-luna", 300)
	changed := item
	changed.ID = "cmp_other"
	thought := modeltest.Thought("another server") // Lesson 103
	say := codexapi.UserMessage
	for name, over := range map[string]func(*codexapi.Client) model.Model{
		"HTTP": func(c *codexapi.Client) model.Model { return model.Streaming{Client: c} },
		"WebSocket": func(c *codexapi.Client) model.Model {
			m := &model.WebSocket{Client: c}
			t.Cleanup(func() { _ = m.Close() })
			return m
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := apitest.New(t, modeltest.Items(item), modeltest.Answer("好。"), modeltest.Answer("好。"))
			m := over(&codexapi.Client{BaseURL: s.URL(), APIKey: "test", IdleTimeout: 2 * time.Second})
			for _, tt := range []struct {
				model string
				input []codexapi.Item
				want  string // of the error; "": there is none
			}{
				{"gpt-6-luna", []codexapi.Item{say("一"), codexapi.CompactionTrigger()}, ""},
				{"gpt-6-luna", []codexapi.Item{item, say("二")}, ""},
				{"gpt-5.5", []codexapi.Item{item, say("二")}, "compaction_model_incompatible"},
				{"gpt-6-luna", []codexapi.Item{changed, say("二")}, "invalid_encrypted_content"},
				{"gpt-6-luna", []codexapi.Item{modeltest.Sealed("gpt-5.4-nano", 300), say("二")}, ""},
				{"gpt-6-luna", []codexapi.Item{thought, say("二")}, "item " + thought.ID + " could not be verified"},
				{"gpt-6-luna", []codexapi.Item{codexapi.CompactionTrigger(), say("二")}, "not the last item"},
			} {
				st, err := m.Stream(t.Context(), model.Prompt{Model: tt.model, Input: tt.input})
				var res *codexapi.Response
				if err == nil {
					res, err = model.Collect(st)
				}
				if tt.want != "" {
					if err == nil || !strings.Contains(err.Error(), tt.want) {
						t.Errorf("%s, %s first: %v, want %q", tt.model, tt.input[0].Type, err, tt.want)
					}
					if _, un := model.AsUnreadable(err); un != !strings.Contains(tt.want, "last item") {
						t.Errorf("%s: that it cannot be read: %v", err, un)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s, %s first: %v", tt.model, tt.input[0].Type, err)
				}
				if modeltest.Triggered(tt.input) && (len(res.Output) != 1 || res.Output[0].Type != "compaction" || res.Output[0].ID != item.ID || res.Output[0].EncryptedContent != item.EncryptedContent) {
					t.Errorf("it answered %+v", res.Output)
				}
			}
			if in := s.Prompts()[1].Input; in[0].EncryptedContent != item.EncryptedContent {
				t.Errorf("it went back as %+v", in[0])
			}
		})
	}
}
