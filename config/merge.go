package config

// Merge merges overlay into base, overlay winning: a table merges with the
// table below it, key by key, at any depth; any other value replaces what
// was there, an array too. Values of overlay go into base as they are, so
// base must be the only one to keep using them: Stack.Effective merges
// into a new table, and copies tables as it goes.
//
// Arrays replace, they do not add up: project_root_markers = [".hg"] in a
// project means "the root is marked by .hg", not ".git or .hg"; there is
// no rule for adding up that is right for every array. Codex merges the
// same way (merge_toml_values, config/src/merge.rs), with a few keys of
// its own handled apart.
func Merge(base, overlay map[string]any) {
	for k, v := range overlay {
		sub, isTable := v.(map[string]any)
		if !isTable {
			base[k] = v
			continue
		}
		into, ok := base[k].(map[string]any)
		if !ok {
			// Nothing, or something that is not a table: the table
			// replaces it. A copy, so that a later merge into it
			// changes no layer.
			into = map[string]any{}
			base[k] = into
		}
		Merge(into, sub)
	}
}
