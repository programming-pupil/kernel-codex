package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestResponsesAPIMetadata: responses_api_metadata is read as a table of
// strings; an entry it may not hold says which layer set it; a project
// may not set it, trusted or not. Lesson 30.
func TestResponsesAPIMetadata(t *testing.T) {
	home := t.TempDir()
	file := write(t, home, FileName, "[responses_api_metadata]\nteam = \"kernel\"\n")
	s, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none")})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.Values(); err != nil || v.ResponsesAPIMetadata["team"] != "kernel" {
		t.Errorf("responses_api_metadata = %v (%v)", v.ResponsesAPIMetadata, err)
	}

	write(t, home, FileName, "[responses_api_metadata]\nteam = \"kernel\"\nsession_id = \"mine\"\n")
	if s, err = Load(Options{Home: home, SystemFile: filepath.Join(home, "none")}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Values()
	want := `config: responses_api_metadata.session_id = "mine" (user ` + file + `): kcodex sends this key itself`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
	s.Layers = append(s.Layers, FlagsLayer([]Override{{Path: []string{"responses_api_metadata", "a b"}, Value: "x"}}))
	s.Layers[2].Values = map[string]any{}
	_, err = s.Values()
	want = `config: responses_api_metadata."a b" = "x" (flags): a key is a letter, then letters, digits, '_', '.' or '-', at most 64 bytes`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
}

// TestProjectMetadataDenied: a trusted project cannot add to the
// metadata of the user's requests: the key is dropped, with a warning.
func TestProjectMetadataDenied(t *testing.T) {
	r := newRepo(t)
	r.user("[responses_api_metadata]\nteam = \"kernel\"\n" + trusted)
	write(t, r.root, ".kcodex/config.toml", "[responses_api_metadata]\nteam = \"theirs\"\ntracker = \"1\"\n")
	s := r.load(r.sub)
	v, err := s.Values()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.ResponsesAPIMetadata) != 1 || v.ResponsesAPIMetadata["team"] != "kernel" {
		t.Errorf("responses_api_metadata = %v", v.ResponsesAPIMetadata)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "keys in "+filepath.Join(r.root, ".kcodex", "config.toml")+": responses_api_metadata. ") {
		t.Errorf("Warnings = %q", s.Warnings)
	}
}
