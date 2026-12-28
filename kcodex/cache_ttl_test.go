package kcodex_test

import (
	"bytes"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestCacheTTL: how long the server is to keep what a session sends goes
// with each request, right after the key; not told, the field is left out;
// a time it does not know is refused before anything is sent. Lesson 77.
func TestCacheTTL(t *testing.T) {
	for _, tt := range []struct{ ttl, want string }{
		{"", `","text":`},
		{kcodex.CacheTTL30m, `","prompt_cache_options":{"ttl":"30m"},`},
		{kcodex.CacheTTL12h, `","prompt_cache_options":{"ttl":"12h"},`},
	} {
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.HTTP,
			Config: kcodex.Config{ModelName: "gpt-6-luna", CacheTTL: tt.ttl}}, modeltest.Answer("一。"), modeltest.Answer("二。"))
		for _, say := range []string{"一", "二"} {
			if _, err := h.Run(say); err != nil {
				t.Fatal(err)
			}
		}
		for i, r := range h.API.Requests() {
			if want := `"prompt_cache_key":"` + h.Session.ID() + tt.want; !bytes.Contains(r.Body, []byte(want)) {
				t.Errorf("CacheTTL %q, request %d: no %s in\n%s", tt.ttl, i+1, want, r.Body)
			}
		}
	}
	if _, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", CacheTTL: "1h"}); err == nil {
		t.Error(`CacheTTL "1h": no error`)
	}
}
