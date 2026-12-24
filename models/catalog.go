package models

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Catalog is a list of models, in the shape Codex's catalog has
// everywhere: built in, in a file, from a server ({"models": [...]}).
// Codex's ModelsResponse.
type Catalog struct {
	Models []Info `json:"models"`
}

//go:embed models.json
var bundledJSON []byte

var bundled = func() Catalog {
	c, err := ParseCatalog(bundledJSON)
	if err != nil {
		panic("models: models.json: " + err.Error())
	}
	return c
}()

// BundledCatalog is the catalog built into kcodex: Codex's, of the release
// kcodex follows. A copy: the caller may change it. Codex's
// bundled_models_response.
func BundledCatalog() Catalog {
	c := Catalog{Models: slices.Clone(bundled.Models)}
	for i := range c.Models {
		c.Models[i] = c.Models[i].clone()
	}
	return c
}

// clone is m with its own slices and maps.
func (m Info) clone() Info {
	m.SupportedReasoningLevels = slices.Clone(m.SupportedReasoningLevels)
	m.InputModalities = slices.Clone(m.InputModalities)
	if a := m.AvailableAccessPrograms; a != nil { // Lesson 37
		m.AvailableAccessPrograms = &AccessPrograms{Cyber: slices.Clone(a.Cyber), DaybreakAvailability: a.DaybreakAvailability}
	}
	m.ExperimentalSupportedTools = slices.Clone(m.ExperimentalSupportedTools) // Lesson 62
	m.ModelMessages.Tools = m.ModelMessages.Tools.clone()
	return m
}

// ParseCatalog reads a catalog. An entry must have each field of
// required, or the catalog is not read: nor is it in Codex. A field with a
// default may be left out (Info.UnmarshalJSON); a field kcodex does not
// read is let through, as a newer catalog may have more.
func ParseCatalog(b []byte) (Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return Catalog{}, err
	}
	var raw struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return Catalog{}, err
	}
	for i, m := range c.Models {
		name := m.Slug
		if name == "" {
			name = fmt.Sprintf("models[%d]", i)
		}
		for _, k := range required {
			if _, ok := raw.Models[i][k]; !ok {
				return Catalog{}, fmt.Errorf("%s: no %s", name, k)
			}
		}
		if m.Slug == "" {
			return Catalog{}, fmt.Errorf("models[%d]: no slug", i)
		}
		if err := m.TruncationPolicy.check(); err != nil {
			return Catalog{}, fmt.Errorf("%s: truncation_policy: %w", m.Slug, err)
		}
	}
	return c, nil
}

// required are the fields of an entry that have no default: those of
// Codex's ModelInfo, of the ones kcodex reads. Codex's own catalog has
// them all; one written by hand must have them too.
var required = []string{"slug", "display_name", "visibility", "priority", "supported_in_api",
	"supported_reasoning_levels", "support_verbosity", "shell_type", "truncation_policy"}

func (p TruncationPolicy) check() error {
	if p.Mode != Bytes && p.Mode != Tokens {
		return fmt.Errorf("mode is %q: want %q or %q", p.Mode, Bytes, Tokens)
	}
	if p.Limit <= 0 {
		return errors.New("no limit")
	}
	return nil
}
