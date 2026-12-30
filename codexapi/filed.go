package codexapi

import (
	"bytes"
	"encoding/json"
)

// Filed is an Item as a line of a session's file has it: the bytes that are
// sent, and its Notes after them, under Codex's name. What is read from a
// server is an Item, and has none, whatever it says: only a file of kcodex's
// own is believed.
type Filed Item

// notesKey is where Codex has the notes (InternalChatMessageMetadataPassthrough,
// protocol/src/models.rs).
const notesKey = "internal_chat_message_metadata_passthrough"

type filedNotes struct {
	Kinds []string     `json:"content_item_kinds"`
	By    []filedNoted `json:"content_item_metadata,omitempty"`
}

type filedNoted struct {
	Provenance filedAuthor `json:"provenance"`
}

// filedAuthor is an Author as Codex writes it: ByAdmin is ByInstructions with
// the flag, which ByInstructions always has.
type filedAuthor struct {
	Type      string `json:"type"`
	Managed   *bool  `json:"from_additional_requirements,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

func filed(a Author) filedAuthor {
	f := filedAuthor{Type: a.Type, Namespace: a.Namespace}
	managed := a.Type == ByAdmin
	switch a.Type {
	case "":
		f.Type = ByUnknown
	case ByInstructions, ByAdmin:
		f.Type, f.Managed = ByInstructions, &managed
	}
	return f
}

func (f filedAuthor) author() Author {
	switch {
	case f.Type == "":
		return Author{Type: ByUnknown}
	case f.Type == ByInstructions && f.Managed != nil && *f.Managed:
		return Author{Type: ByAdmin}
	}
	return Author{Type: f.Type, Namespace: f.Namespace}
}

// MarshalJSON is Item's, with the notes added at the end.
func (f Filed) MarshalJSON() ([]byte, error) {
	b, err := Item(f).MarshalJSON()
	if err != nil || f.Notes == nil {
		return b, err
	}
	n := filedNotes{Kinds: []string{}}
	known := false
	for _, note := range f.Notes {
		by := filed(note.By)
		known = known || by.Type != ByUnknown
		n.Kinds, n.By = append(n.Kinds, note.Kind), append(n.By, filedNoted{by})
	}
	if !known {
		n.By = nil
	}
	notes, err := marshal(n)
	if err != nil {
		return nil, err
	}
	b = append(bytes.TrimSuffix(b, []byte("}")), `,"`+notesKey+`":`...)
	return append(append(b, notes...), '}'), nil
}

// UnmarshalJSON is Item's, with the notes. No notes at all are nil: a file of
// a kcodex before Lesson 87. Notes that cannot be read are not: there were
// some, and nothing is known of any part (Notes is empty, and not nil).
func (f *Filed) UnmarshalJSON(b []byte) error {
	if err := (*Item)(f).UnmarshalJSON(b); err != nil {
		return err
	}
	f.Notes = nil
	var line struct {
		Notes struct {
			Kinds json.RawMessage `json:"content_item_kinds"`
			By    json.RawMessage `json:"content_item_metadata"`
		} `json:"internal_chat_message_metadata_passthrough"`
	}
	if json.Unmarshal(b, &line) != nil {
		f.Notes = []Note{}
		return nil
	}
	if k := line.Notes.Kinds; len(k) == 0 || string(k) == "null" {
		return nil
	}
	var kinds []string
	if json.Unmarshal(line.Notes.Kinds, &kinds) != nil {
		kinds = nil
	}
	var by []filedNoted
	if json.Unmarshal(line.Notes.By, &by) != nil || len(by) != len(kinds) {
		by = make([]filedNoted, len(kinds)) // which is whose, nobody can say
	}
	f.Notes = make([]Note, len(kinds))
	for i, k := range kinds {
		f.Notes[i] = Note{Kind: k, By: by[i].Provenance.author()}
	}
	return nil
}
