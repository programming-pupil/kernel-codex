package codexapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Lesson 87.

// TestFiled: a line of a session's file is the item as it is sent, letter for
// letter, with its notes at the end; and is read back whole.
func TestFiled(t *testing.T) {
	it := Item{Type: "message", Role: "user", Content: []ContentPart{TextPart("a < b && c"), ImagePart("data:image/png;base64,AAAA"), TextPart("规矩"), TextPart("时间"), TextPart("?")},
		Notes: []Note{{UserText, Author{Type: ByUser}}, {UserImage, Author{Type: ByUser}}, {"generic.developer_instructions", Author{Type: ByInstructions}},
			{"current_time.reminder", Author{Type: ByTool, Namespace: "clock"}}, {"managed_config.developer_instructions", Author{Type: ByAdmin}}}}
	sent, err := marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sent), "content_item") || strings.Contains(string(sent), "user.text") {
		t.Errorf("the notes are sent: %s", sent)
	}
	line, err := marshal(Filed(it))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSuffix(string(sent), "}") + `,"internal_chat_message_metadata_passthrough":{` +
		`"content_item_kinds":["user.text","user.image","generic.developer_instructions","current_time.reminder","managed_config.developer_instructions"],` +
		`"content_item_metadata":[{"provenance":{"type":"user"}},{"provenance":{"type":"user"}},` +
		`{"provenance":{"type":"developer_instructions","from_additional_requirements":false}},{"provenance":{"type":"tool","namespace":"clock"}},` +
		`{"provenance":{"type":"developer_instructions","from_additional_requirements":true}}]}}`
	if string(line) != want {
		t.Errorf("the line is\n%s\nwant\n%s", line, want)
	}
	var back Filed
	if err := json.Unmarshal(line, &back); err != nil || !reflect.DeepEqual(Item(back), it) {
		t.Errorf("read back: %v\n%+v\nwant\n%+v", err, back, it)
	}
	var reply Item
	if err := json.Unmarshal(line, &reply); err != nil || reply.Notes != nil {
		t.Errorf("a server says who wrote what, and is believed: %v, %+v", err, reply.Notes)
	}
	it.Notes = nil
	if line, _ := marshal(Filed(it)); string(line) != string(sent) {
		t.Errorf("an item with no notes is written as\n%s\nwant\n%s", line, sent)
	}
}

// TestFiledNotes: what is read of the notes of a file that another version
// wrote, or somebody changed. No notes are nil; notes that make no sense are
// not: something is known to be missing.
func TestFiledNotes(t *testing.T) {
	unknown := Author{Type: ByUnknown}
	for name, tt := range map[string]struct {
		notes string // the member's value; "": it is not there
		want  []Note
	}{
		"none":                 {"", nil},
		"null":                 {`null`, nil},
		"other metadata alone": {`{"turn_id":"1"}`, nil},
		"null kinds":           {`{"content_item_kinds":null}`, nil},
		"none of any part":     {`{"content_item_kinds":[]}`, []Note{}},
		"kinds alone":          {`{"content_item_kinds":["user.text"]}`, []Note{{UserText, unknown}}},
		"a source of no type":  {`{"content_item_kinds":["user.text"],"content_item_metadata":[{}]}`, []Note{{UserText, unknown}}},
		"a source not known":   {`{"content_item_kinds":["x.y"],"content_item_metadata":[{"provenance":{"type":"robot"}}]}`, []Note{{"x.y", Author{Type: "robot"}}}},
		"fewer sources":        {`{"content_item_kinds":["user.text","user.text"],"content_item_metadata":[{"provenance":{"type":"harness"}}]}`, []Note{{UserText, unknown}, {UserText, unknown}}},
		"sources of no shape":  {`{"content_item_kinds":["user.text"],"content_item_metadata":7}`, []Note{{UserText, unknown}}},
		"kinds of no shape":    {`{"content_item_kinds":{"0":"user.text"}}`, []Note{}},
		"not an object":        {`"user.text"`, []Note{}},
	} {
		line := `{"type":"message","role":"user","content":[{"type":"input_text","text":"好"}]`
		if tt.notes != "" {
			line += `,"internal_chat_message_metadata_passthrough":` + tt.notes
		}
		got := Filed{Notes: []Note{{"left.over", unknown}}}
		if err := json.Unmarshal([]byte(line+"}"), &got); err != nil || got.Content[0].Text != "好" || !reflect.DeepEqual(got.Notes, tt.want) {
			t.Errorf("%s: %v, %#v; want %#v", name, err, got.Notes, tt.want)
		}
	}
}
