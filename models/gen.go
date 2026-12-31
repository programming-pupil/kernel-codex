//go:build ignore

// gen makes models.json out of Codex's: the same models, in the same
// order, with only the fields Info reads, in Info's order. A field Codex's
// entry leaves out is left out here too, so that it takes its default
// (Info.UnmarshalJSON) as it does in Codex.
//
//	go run gen.go -codex <codex-rs>/models-manager/models.json -o models.json
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/programming-pupil/kernel-codex/models"
)

func main() {
	codex := flag.String("codex", "", "Codex's models.json")
	out := flag.String("o", "models.json", "the file to write")
	flag.Parse()
	if err := gen(*codex, *out); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func gen(codex, out string) error {
	b, err := os.ReadFile(codex)
	if err != nil {
		return err
	}
	var in struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	keys := jsonKeys(reflect.TypeOf(models.Info{}))
	var w bytes.Buffer
	w.WriteString("{\n  \"models\": [")
	for i, m := range in.Models {
		if i > 0 {
			w.WriteString(",")
		}
		w.WriteString("\n    {")
		n := 0
		for _, k := range keys {
			v, ok := m[k]
			if !ok {
				continue
			}
			if k == "model_messages" { // tens of thousands of bytes: only what Info reads (Lesson 58)
				var msgs models.ModelMessages
				if err := json.Unmarshal(v, &msgs); err != nil {
					return fmt.Errorf("%s: %w", k, err)
				}
				msgs.InstructionsTemplate = nil                 // Codex's own words: kcodex has its own (Lesson 78)
				msgs.TokenBudget = models.TokenBudgetMessages{} // for tools kcodex has not (Lesson 106)
				if v, err = json.Marshal(msgs); err != nil {
					return err
				}
				if string(v) == "{}" {
					continue
				}
			}
			if n > 0 {
				w.WriteString(",")
			}
			n++
			var ind bytes.Buffer
			if err := json.Indent(&ind, v, "      ", "  "); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
			fmt.Fprintf(&w, "\n      %q: %s", k, ind.Bytes())
		}
		w.WriteString("\n    }")
	}
	w.WriteString("\n  ]\n}\n")
	if _, err := models.ParseCatalog(w.Bytes()); err != nil {
		return err
	}
	return os.WriteFile(out, w.Bytes(), 0o644)
}

// jsonKeys are the JSON names of t's fields, in order, but those with no
// name in JSON ("-").
func jsonKeys(t reflect.Type) []string {
	var keys []string
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}
