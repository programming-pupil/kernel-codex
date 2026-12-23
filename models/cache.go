package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Lesson 34: the catalog a server sent, kept in a file, so that the next
// start of kcodex need not ask again for a while. Codex's FileModelsCache
// (models-manager/src/cache.rs).

// CacheFile is the cache's name, in the kcodex home. Codex's is
// models_cache.json in its own.
const CacheFile = "models_cache.json"

// DefaultCacheTTL is how long a catalog from the server is used without
// asking again: Codex's DEFAULT_MODEL_CACHE_TTL.
const DefaultCacheTTL = 5 * time.Minute

// CacheEntry is what the cache file holds: the catalog as the server sent
// it, and what says whether it may be used. Codex's ModelsCacheEntry, the
// same JSON.
type CacheEntry struct {
	// FetchedAt is when the server sent the catalog, or last said that it
	// had not changed. The zero time marks one the server refused to give
	// (Invalidate): never used, whatever its age.
	FetchedAt time.Time `json:"fetched_at"`
	// ETag is the reply's: the version of the catalog.
	ETag string `json:"etag,omitempty"`
	// ClientVersion is the client the catalog is for (ClientVersion): a
	// kcodex that reads another version's catalog asks again.
	ClientVersion string `json:"client_version,omitempty"`
	// Identity is who asked, where (Source.Identity): a digest, no key in
	// it. An entry of another identity is not used.
	Identity string `json:"identity,omitempty"`
	// Models is the server's list, as it came.
	Models json.RawMessage `json:"models"`
}

// Catalog is the entry's models, read the way ParseCatalog reads any
// catalog.
func (e CacheEntry) Catalog() (Catalog, error) {
	return ParseCatalog(append(append([]byte(`{"models":`), e.Models...), '}'))
}

// FileCache keeps one catalog in a file.
type FileCache struct {
	// Path is the file: CacheFile, in the kcodex home.
	Path string
	// TTL is how long an entry may be used. 0: DefaultCacheTTL.
	TTL time.Duration
}

func (c *FileCache) ttl() time.Duration {
	if c.TTL > 0 {
		return c.TTL
	}
	return DefaultCacheTTL
}

// Load returns the entry, if it may be used by a client of version, asking
// as identity, now. Otherwise why says why not: no file, a file that
// cannot be read, an entry of another client version, of another
// identity, one the server refused (Invalidate), one older than the TTL.
// A cache that cannot be read is no reason to fail: the server is asked
// instead, as in Codex.
func (c *FileCache) Load(version, identity string) (e CacheEntry, why string) {
	e, err := c.read()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return CacheEntry{}, "no cache yet"
	case err != nil:
		return CacheEntry{}, "unreadable: " + err.Error()
	case e.ClientVersion != version:
		return CacheEntry{}, fmt.Sprintf("for client version %q, not %q", e.ClientVersion, version)
	case e.Identity == "" || e.Identity != identity:
		return CacheEntry{}, "fetched by another provider or key"
	case e.FetchedAt.IsZero():
		return CacheEntry{}, "the server refused the last fetch"
	}
	if age := time.Since(e.FetchedAt); age > c.ttl() {
		return CacheEntry{}, fmt.Sprintf("stale: fetched %s ago, TTL %s", age.Round(time.Second), c.ttl())
	}
	return e, ""
}

// Store writes e in place of what the file held. It writes a file next
// to it, then renames it over the old one: a kcodex that reads the cache
// at the same moment reads the old entry or the new one, never half of
// one, nor does one that writes it at the same moment undo half of it.
func (c *FileCache) Store(e CacheEntry) error {
	b, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(c.Path)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), c.Path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Renew makes the entry new again: the server says that the catalog of
// etag is still the one in force, so there is nothing to fetch. Only an
// entry of the same version, identity and ETag, and only once it is past
// half its TTL: a reply comes with the ETag every turn, and a file
// written each time would be a write a turn for nothing. Codex's
// refresh_ttl does the same.
func (c *FileCache) Renew(version, identity, etag string) error {
	e, err := c.read()
	if err != nil {
		return err
	}
	if e.ClientVersion != version || e.Identity != identity || e.ETag != etag || e.FetchedAt.IsZero() ||
		time.Since(e.FetchedAt) <= c.ttl()/2 {
		return nil
	}
	e.FetchedAt = time.Now()
	return c.Store(e)
}

// Invalidate marks the entry of version and identity as one the server
// refused: a 401 or 403 to a catalog that is the provider's whole one. It
// keeps who it was for, and no models; Load never uses it, so a kcodex
// started after the refusal asks again instead of using the old list.
// Codex sets fetched_at to the earliest time there is, to the same end.
func (c *FileCache) Invalidate(version, identity string) error {
	e, err := c.read()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if e.ClientVersion != version || e.Identity != identity {
		return nil
	}
	e.FetchedAt, e.ETag, e.Models = time.Time{}, "", json.RawMessage("[]")
	return c.Store(e)
}

func (c *FileCache) read() (CacheEntry, error) {
	b, err := os.ReadFile(c.Path)
	if err != nil {
		return CacheEntry{}, err
	}
	var e CacheEntry
	if err := json.Unmarshal(b, &e); err != nil {
		return CacheEntry{}, err
	}
	return e, nil
}
