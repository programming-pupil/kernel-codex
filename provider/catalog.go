package provider

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 34: the provider's own model catalog, at ModelCatalogURL.

// absolute reports whether s is an address to send a request to: a scheme
// of http or https, and a host.
func absolute(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// CatalogIdentity says whose catalog p's would be: a digest of where the
// requests go (name, base URL, catalog URL, query parameters), the
// headers they carry, and how they are signed (the key; an auth
// command, the command). A cached catalog of another identity is not
// used (models.Source.Identity): another key, or another gateway, may
// list other models. Only the digest is kept, never the key. Codex's
// models_identity.rs takes the same fields, each with its length before
// it, so that two fields side by side cannot pass for two others.
//
// Codex puts in the token an auth command prints, as for a key: a new
// token may be another account's. kcodex puts in the command, which
// stays: the command's token changes as often as it runs out, and the
// catalog with it would be fetched again each time.
func (p Info) CatalogIdentity(env LookupEnv) (string, error) {
	key, err := p.Key(env)
	if err != nil {
		return "", err
	}
	d := sha256.New()
	count := func(n int) { _ = binary.Write(d, binary.LittleEndian, uint64(n)) }
	field := func(s string) {
		count(len(s))
		d.Write([]byte(s))
	}
	field("models-cache-v1")
	field(p.Name)
	field(cmp.Or(p.BaseURL, codexapi.DefaultBaseURL))
	field(p.ModelCatalogURL)
	q := p.Query()
	count(len(q))
	for _, k := range slices.Sorted(maps.Keys(q)) {
		field(k)
		field(q.Get(k))
	}
	h := p.Header(env)
	if key != "" {
		h.Set("Authorization", "Bearer "+key)
	}
	if a := p.Auth; a != nil {
		h.Set("Authorization", "command "+strings.Join(append([]string{a.Command}, a.Args...), "\x00"))
	}
	count(len(h))
	for _, k := range slices.Sorted(maps.Keys(h)) {
		field(k)
		field(h.Get(k))
	}
	return hex.EncodeToString(d.Sum(nil)), nil
}
