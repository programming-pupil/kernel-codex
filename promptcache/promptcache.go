// Package promptcache says, of two requests sent one after the other, how
// far the second starts as the first did, and what it is that does not.
//
// Each request carries the whole conversation, and the server keeps what
// it has worked out of one for the next. It can use that only as far as the
// next one starts the same: what comes after a word that is not the same is
// read anew. So a request that only adds at its end costs what it adds, and
// one that changes something near its start costs all of it again, though
// every word but one is what it was. Nothing fails, and no answer is worse:
// the only sign is in the usage. This package is for seeing it before that.
//
// Codex compares a request with the one before for another reason, to send
// over a WebSocket only what is new (responses_request_properties_mismatch
// and get_incremental_items in core/src/client.rs), and logs why it cannot.
// kcodex does that with this package too. Lesson 77.
package promptcache

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Setting is a field of the request, other than its input, that is not
// what it was.
type Setting struct {
	// Name is the field's, as the request has it: "tools", "reasoning".
	// Codex's reasons are these and "_changed".
	Name string
	// Old and New are its values, as JSON; "" if it was left out.
	Old, New string
}

// Diff is how a request differs from the one before it.
type Diff struct {
	// Settings are the fields that are not the same, in the order they
	// have in the body. The input is not one of them, nor is what says who
	// asks: that is no part of what the model reads.
	Settings []Setting
	// Same is how many items the two inputs start with in common, and Lost
	// how many more the first one had: 0 if the second only adds to it.
	Same, Lost int
}

// OnlyAdds reports whether the second request is the first with more at the
// end of its input, or the same.
func (d Diff) OnlyAdds() bool { return len(d.Settings) == 0 && d.Lost == 0 }

// Compare says how b differs from a, the request before it.
func Compare(a, b codexapi.ResponsesRequest) Diff {
	d := Diff{Settings: settings(a, b)}
	for d.Same < len(a.Input) && d.Same < len(b.Input) && SameItem(a.Input[d.Same], b.Input[d.Same]) {
		d.Same++
	}
	d.Lost = len(a.Input) - d.Same
	return d
}

// SameItem reports whether a and b are the same item, as they are sent. A
// space more is another item.
func SameItem(a, b codexapi.Item) bool {
	ja, erra := json.Marshal(a)
	jb, errb := json.Marshal(b)
	return erra == nil && errb == nil && bytes.Equal(ja, jb)
}

// notCompared are the fields that settings leaves out. The input is
// compared item by item. The access program (Lesson 37) the server checks
// for each reply, one that carries on from another included, and it has
// nothing to do with what the input was: Codex leaves it out too ("Access
// programs are authorized per response, including continuations, without
// replaying input").
var notCompared = []string{"input", "client_metadata", "access_programs"}

// settings are the fields that are not the same in a and b. It goes through
// all the fields there are: one added to ResponsesRequest is compared too,
// without a word here. Codex has its compiler see to that ("Keep the
// destructuring exhaustive so new request fields require an explicit reuse
// decision").
func settings(a, b codexapi.ResponsesRequest) []Setting {
	var out []Setting
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	for i := range va.NumField() {
		name, options, _ := strings.Cut(va.Type().Field(i).Tag.Get("json"), ",")
		if name == "-" || slices.Contains(notCompared, name) {
			continue // "-": how it is sent, not what
		}
		x, y := value(va.Field(i), options), value(vb.Field(i), options)
		if x != y {
			out = append(out, Setting{name, x, y})
		}
	}
	if a.ResponsesLite != b.ResponsesLite { // a header, and what the server makes of the rest
		out = append(out, Setting{"responses_lite", value(reflect.ValueOf(a.ResponsesLite), ""), value(reflect.ValueOf(b.ResponsesLite), "")})
	}
	return out
}

// value is a field's value as JSON, or "" if the request leaves it out.
func value(v reflect.Value, options string) string {
	if strings.Contains(options, "omitempty") && (v.IsZero() || v.Kind() == reflect.Slice && v.Len() == 0) {
		return ""
	}
	b, err := json.Marshal(v.Interface())
	if err != nil {
		return "(" + err.Error() + ")" // the request cannot be sent either
	}
	return string(b)
}
