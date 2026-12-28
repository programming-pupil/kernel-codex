package models

import (
	"errors"
	"fmt"
	"os"
)

// Overrides are what the config changes of a model's entry, whatever the
// model. 0 changes nothing. Codex's ModelsManagerConfig, applied by
// with_config_overrides.
type Overrides struct {
	// ContextWindow is the window, in tokens (model_context_window): at
	// most the entry's MaxContextWindow, if it has one.
	ContextWindow int64
	// AutoCompactTokenLimit is when to compact the history, in tokens
	// (model_auto_compact_token_limit). AutoCompactThreshold still holds
	// it to 90% of the window.
	AutoCompactTokenLimit int64
	// ToolOutputTokenLimit is how much of a tool's output to keep, in
	// tokens (tool_output_token_limit). The entry's mode stays: an entry
	// that counts bytes gets 4 bytes a token.
	ToolOutputTokenLimit int64
}

// BytesPerToken is how many bytes a token is taken to be, where bytes and
// tokens are traded: Codex's APPROX_BYTES_PER_TOKEN.
const BytesPerToken = 4

// Apply is m with o's changes.
func (o Overrides) Apply(m Info) Info {
	if o.ContextWindow > 0 {
		m.ContextWindow = o.ContextWindow
		if m.MaxContextWindow > 0 && m.ContextWindow > m.MaxContextWindow {
			m.ContextWindow = m.MaxContextWindow
		}
	}
	if o.AutoCompactTokenLimit > 0 {
		m.AutoCompactTokenLimit = o.AutoCompactTokenLimit
	}
	if o.ToolOutputTokenLimit > 0 {
		limit := o.ToolOutputTokenLimit
		if m.TruncationPolicy.Mode == Bytes {
			limit *= BytesPerToken
		}
		m.TruncationPolicy.Limit = limit
	}
	return m
}

// ReadCatalog reads the catalog in file, the one the config names
// (model_catalog_json): it takes the place of the built-in one, so it must
// hold one model at least, and each must have a system prompt, "" if it is
// to have none: a model with none by mistake would run, and work badly, and
// nobody would know why. Codex reads it once, when it starts, and does not
// start if it cannot (load_catalog_json).
//
// A catalog a server lists is let through without (ParseCatalog), where
// Codex reads none of it: kcodex has a prompt of its own to give those
// models (package instructions). Lesson 78.
func ReadCatalog(file string) (Catalog, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return Catalog{}, fmt.Errorf("model_catalog_json: %w", err)
	}
	c, err := ParseCatalog(b)
	if err != nil {
		return Catalog{}, fmt.Errorf("model_catalog_json %s: %w", file, err)
	}
	if len(c.Models) == 0 {
		return Catalog{}, fmt.Errorf("model_catalog_json %s: %w", file, errNoModels)
	}
	for _, m := range c.Models {
		if m.ModelMessages.InstructionsTemplate == nil {
			return Catalog{}, fmt.Errorf("model_catalog_json %s: model `%s` is missing both `base_instructions` and "+
				"`model_messages.instructions_template`", file, m.Slug)
		}
	}
	return c, nil
}

var errNoModels = errors.New("it must hold one model at least")
