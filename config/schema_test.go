package config

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestSchemaFile: config.schema.json is what Schema makes from Values. A
// key added to Values and not to the file fails here: run the tests with
// KCODEX_UPDATE_SNAPSHOTS=1 to write the file anew, and read its diff.
func TestSchemaFile(t *testing.T) {
	got, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(modeltest.UpdateSnapshots) != "" {
		if err := os.WriteFile(SchemaFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(SchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is not what Schema makes: run the tests with %s=1 to write it anew", SchemaFile, modeltest.UpdateSnapshots)
	}
}

// TestSchemaKeys: the schema has each key Values has, the features of the
// registry, the values of an enum key, and no room for any other key.
func TestSchemaKeys(t *testing.T) {
	b, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties map[string]struct {
			Type                 string
			Properties           map[string]map[string]any
			AdditionalProperties any
		}
		AdditionalProperties bool
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.AdditionalProperties {
		t.Error("the schema lets any key through")
	}
	for _, key := range []string{"model", "model_reasoning_effort", "openai_base_url", "project_root_markers",
		"projects", "features", "suppress_unstable_features_warning", "responses"} {
		if _, ok := s.Properties[key]; !ok {
			t.Errorf("no %s", key)
		}
	}
	if n := len(s.Properties); n != valuesType.NumField() {
		t.Errorf("%d keys, Values has %d fields", n, valuesType.NumField())
	}
	f := s.Properties["features"]
	if _, ok := f.Properties["instant_interrupt"]; !ok || f.AdditionalProperties != false {
		t.Errorf("features: %+v", f)
	}
	mode := s.Properties["responses"].Properties["process_mode"]
	if e, _ := json.Marshal(mode["enum"]); string(e) != `["streaming","after_complete_response"]` {
		t.Errorf("process_mode: %v", mode)
	}
}
