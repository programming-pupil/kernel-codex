package codemode_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codemode"
)

func TestType(t *testing.T) {
	for _, tc := range []struct{ schema, want string }{
		{`{"type":"string"}`, "string"},
		{`{"type":"integer"}`, "number"},
		{`{"type":["string","null"]}`, "string | null"},
		{`{"type":["integer","number"]}`, "number"},
		{`{"enum":["paid","open"]}`, `"paid" | "open"`},
		{`{"const":"paid"}`, `"paid"`},
		{`{"type":"array","items":{"type":"string"}}`, "string[]"},
		{`{"type":"array","items":{"anyOf":[{"type":"string"},{"type":"number"}]}}`, "(string | number)[]"},
		{`{"type":"array"}`, "unknown[]"},
		{`{"type":"object"}`, "Record<string, unknown>"},
		{`{"type":"object","additionalProperties":{"type":"number"}}`, "Record<string, number>"},
		{`{"type":["object","null"],"properties":{"id":{"type":"number"}},"required":["id"]}`, "{ id: number } | null"},
		{`{"type":"object","properties":{"id":{"type":"integer","description":"the\norder's */"},"paid-at":{"type":"string"},"lines":{"type":"array","items":{"type":"object","properties":{"sku":{"type":"string"}}}}},"required":["id"]}`,
			`{ id: number /* the order's * / */; lines?: { sku?: string }[]; "paid-at"?: string }`},
		{`{"$ref":"#/$defs/x"}`, "unknown"},
		{`{"allOf":[{"type":"string"}]}`, "unknown"},
		{`{"anyOf":[{"type":"string"},{"$ref":"#/$defs/x"}]}`, "unknown"},
		{`true`, "unknown"},
		{``, "unknown"},
	} {
		if got := codemode.Type(json.RawMessage(tc.schema)); got != tc.want {
			t.Errorf("%s\nis %s\nwant %s", tc.schema, got, tc.want)
		}
	}
}

func TestNames(t *testing.T) {
	got := codemode.Names([]string{"get-order", "get_order", "shop.get_order", "3d", "get_order_2", "get.order"})
	want := []string{"get_order", "get_order_2", "shop__get_order", "_3d", "get_order_2_2", "get__order"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
