package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 34: the catalog in force, kept up to date from a server. The
// built-in catalog is the one of the release kcodex follows; a server
// knows which models are out now, and which this key may use. A Manager
// asks it, keeps what it said in a cache for a while (FileCache), and
// falls back on what it has when it cannot be asked. Codex's
// OpenAiModelsManager (models-manager/src/manager.rs).

// ClientVersion is the client_version kcodex asks a server for the
// catalog of: the Codex release whose catalog kcodex reads, major,
// minor and patch only, as Codex sends its own (client_version_to_whole).
const ClientVersion = "0.172.0"

// FetchTimeout is how long one fetch of the catalog may take: Codex's
// MODELS_REFRESH_TIMEOUT. A server that does not answer does not hold up
// a session's start for longer.
const FetchTimeout = 5 * time.Second

// Source is a server's catalog: where to fetch it, and whose it is.
type Source struct {
	// Fetch asks the server for its catalog, for a client of version:
	// codexapi.Client.ListModels, say.
	Fetch func(ctx context.Context, version string) (*codexapi.ModelsReply, error)
	// Identity says who asks, where: the provider's address, query and
	// headers, the key; a digest (Identity), with no key in it. A cache
	// entry of another identity is not used: another key may see other
	// models. "": no cache.
	Identity string
	// Only makes the server's catalog all there is: a provider's own
	// (model_catalog_url). Nothing built in is merged in, nor stands in
	// when it cannot be fetched; a model is found by its exact name; a 401
	// or 403 empties it. Codex's CatalogSource::ExplicitProvider. Without
	// Only, the built-in catalog is there to fall back on, and to merge
	// into (merge).
	Only bool
}

// Strategy says where Refresh may look for the catalog. Codex's
// RefreshStrategy.
type Strategy int

const (
	// InMemory: the catalog in hand; nothing to load.
	InMemory Strategy = iota
	// Offline: the cache, if fresh; never the server.
	Offline
	// OnlineIfUncached: the cache, if fresh; else the server. What a
	// session starts with.
	OnlineIfUncached
	// Online: the server, whatever the cache holds.
	Online
)

// From says where the catalog in force came from.
type From string

const (
	FromBuiltIn  From = "built in"    // nothing from the server yet: the built-in catalog
	FromCache    From = "cache"       // the server's, from the cache file
	FromServer   From = "server"      // the server's, fetched by this process
	FromRejected From = "rejected"    // Only: the server refused it (401, 403); no models
	FromNothing  From = "nothing yet" // Only: not fetched yet; no models
)

// Status is what a Manager has: what debug models shows.
type Status struct {
	From      From
	FetchedAt time.Time // when the server sent it, or last said it had not changed
	ETag      string
	// CacheMiss is why the cache was not used the last time it was looked
	// at; "" if it was, or was not looked at.
	CacheMiss string
	// Err is why the last fetch failed; nil if it did not, or none was
	// made.
	Err error
}

// Manager is the catalog in force, from the server when it can be had.
// It is safe for use by several goroutines.
type Manager struct {
	src     Source
	cache   *FileCache // nil: none
	builtIn Catalog

	mu       sync.Mutex
	catalog  Catalog // in force: each entry's Origin set
	status   Status
	inFlight *fetch // the fetch under way, if any
	watchers map[int]func()
	nextID   int
}

// fetch is one fetch of the catalog, which every Refresh that wants one
// while it is under way waits for.
type fetch struct {
	done chan struct{}
	err  error
}

// NewManager starts with the built-in catalog in force, or, for a Source
// that is Only, with none; it asks nothing yet. cache may be nil.
func NewManager(src Source, cache *FileCache) *Manager {
	m := &Manager{src: src, cache: cache, builtIn: BundledCatalog(), watchers: map[int]func(){}}
	m.status.From = FromBuiltIn
	if src.Only {
		m.builtIn = Catalog{}
		m.status.From = FromNothing
	}
	m.catalog = withOrigin(m.builtIn, Bundled)
	return m
}

// Catalog is the catalog in force: a copy.
func (m *Manager) Catalog() Catalog {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyCatalog(m.catalog)
}

// Status says where the catalog in force came from.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Lookup is the entry for the model called name in the catalog in force,
// its Origin kept: Provider for a model the server listed, Bundled for a
// built-in one; Fallback's if there is none. A Source that is Only finds
// a model by its exact name, as Codex does a provider's catalog: a
// gateway's names are its own, and a prefix of one may be another model
// altogether.
func (m *Manager) Lookup(name string) Info {
	m.mu.Lock()
	c := m.catalog
	m.mu.Unlock()
	if m.src.Only {
		for _, e := range c.Models {
			if e.Slug == name {
				return e.clone()
			}
		}
		return Fallback(name)
	}
	if e, ok := c.Find(name); ok {
		return e
	}
	return Fallback(name)
}

// Watch calls f each time the catalog in force changes for what the
// server said: a fetch that brought a catalog, a refusal that emptied
// it. Not for one read from the cache, which is what the server said
// before. f runs on the goroutine that made the change, before the
// Refresh that asked for it returns; stop ends it.
func (m *Manager) Watch(f func()) (stop func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	m.watchers[id] = f
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.watchers, id)
	}
}

// Refresh brings the catalog up to date as how says. A fetch that fails
// leaves the catalog in force as it was, the built-in one if there was
// nothing else, and returns the error: there is still a catalog to run
// with. Only a catalog that is the provider's whole one is emptied, on a
// 401 or 403: the key may no longer use any of it.
func (m *Manager) Refresh(ctx context.Context, how Strategy) error {
	switch how {
	case InMemory:
		return nil
	case Offline:
		m.fromCache()
		return nil
	case OnlineIfUncached:
		if m.fromCache() {
			return nil
		}
	}
	return m.fetch(ctx)
}

// SawETag takes the ETag a reply to a request for the model came with
// (codexapi.ModelsETag): the version of the catalog in force at the
// server. The version in hand: the cache entry is renewed (FileCache.Renew),
// nothing is fetched. Another one: the catalog changed, and is fetched.
// Codex's refresh_if_new_etag.
func (m *Manager) SawETag(ctx context.Context, etag string) error {
	m.mu.Lock()
	same := etag != "" && etag == m.status.ETag && (m.status.From == FromServer || m.status.From == FromCache)
	m.mu.Unlock()
	if !same {
		return m.fetch(ctx)
	}
	if m.cache == nil || m.src.Identity == "" {
		return nil
	}
	return m.cache.Renew(ClientVersion, m.src.Identity, etag)
}

// fromCache puts the cache's catalog in force, if it may be used; it
// reports whether it did.
func (m *Manager) fromCache() bool {
	if m.cache == nil || m.src.Identity == "" {
		return false
	}
	m.mu.Lock()
	rejected := m.status.From == FromRejected
	m.mu.Unlock()
	if rejected { // the server's word stands over an older list
		return false
	}
	e, why := m.cache.Load(ClientVersion, m.src.Identity)
	var c Catalog
	if why == "" {
		var err error
		if c, err = e.Catalog(); err != nil {
			why = "unreadable: " + err.Error()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.CacheMiss = why
	if why != "" {
		return false
	}
	m.catalog = merge(m.builtIn, c, m.src.Only)
	m.status.From, m.status.FetchedAt, m.status.ETag = FromCache, e.FetchedAt, e.ETag
	return true
}

// fetch asks the server, once for every Refresh that wants it at the same
// time: the second waits for the fetch the first started, and gets its
// result. Codex has no such thing for its own backend's catalog: two
// refreshes at once fetch twice, and the last one wins.
func (m *Manager) fetch(ctx context.Context) error {
	m.mu.Lock()
	f := m.inFlight
	if f == nil {
		f = &fetch{done: make(chan struct{})}
		m.inFlight = f
		// The fetch is everyone's: one caller giving up must not end it
		// for the others. FetchTimeout ends it.
		go m.run(context.WithoutCancel(ctx), f)
	}
	m.mu.Unlock()
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) run(ctx context.Context, f *fetch) {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	err := m.fetchOnce(ctx)
	m.mu.Lock()
	m.inFlight = nil
	m.status.Err = err
	watchers := make([]func(), 0, len(m.watchers))
	if err == nil || m.status.From == FromRejected {
		for _, id := range slices.Sorted(maps.Keys(m.watchers)) {
			watchers = append(watchers, m.watchers[id])
		}
	}
	m.mu.Unlock()
	for _, w := range watchers { // before the refreshes that waited return
		w()
	}
	f.err = err
	close(f.done)
}

func (m *Manager) fetchOnce(ctx context.Context) error {
	reply, err := m.src.Fetch(ctx, ClientVersion)
	if err != nil {
		var ae *codexapi.APIError
		if m.src.Only && errors.As(err, &ae) &&
			(ae.StatusCode == http.StatusUnauthorized || ae.StatusCode == http.StatusForbidden) {
			m.reject()
		}
		return fmt.Errorf("fetch the model catalog: %w", err)
	}
	var body struct {
		Models json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(reply.Body, &body); err != nil {
		return fmt.Errorf("fetch the model catalog: not a catalog: %w", err)
	}
	if len(body.Models) == 0 {
		return errors.New("fetch the model catalog: not a catalog: no models")
	}
	e := CacheEntry{FetchedAt: time.Now(), ETag: reply.ETag, ClientVersion: ClientVersion,
		Identity: m.src.Identity, Models: body.Models}
	c, err := e.Catalog()
	if err != nil {
		return fmt.Errorf("fetch the model catalog: %w", err)
	}
	if m.src.Only {
		if err := unique(c); err != nil {
			return fmt.Errorf("fetch the model catalog: %w", err)
		}
	}
	if m.cache != nil && m.src.Identity != "" {
		_ = m.cache.Store(e) // a cache that cannot be written costs a fetch next time, no more
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.catalog = merge(m.builtIn, c, m.src.Only)
	m.status = Status{From: FromServer, FetchedAt: e.FetchedAt, ETag: e.ETag, CacheMiss: m.status.CacheMiss}
	return nil
}

// reject empties a catalog the server refused, here and in the cache.
func (m *Manager) reject() {
	m.mu.Lock()
	m.catalog = Catalog{}
	m.status.From, m.status.FetchedAt, m.status.ETag = FromRejected, time.Time{}, ""
	m.mu.Unlock()
	if m.cache != nil && m.src.Identity != "" {
		_ = m.cache.Invalidate(ClientVersion, m.src.Identity)
	}
}

// merge is the catalog in force, given the server's, server. Only: the
// server's alone. Otherwise, if the server lists a model for the picker,
// its list is the whole of it: a model it leaves out is one this key may
// not use. If it lists none, it only adds to the built-in catalog: an
// entry of the same name replaces the built-in one, a new one comes
// after. Codex's apply_remote_models; Codex takes the server's list
// alone only for an API key it discovers models for, or a ChatGPT
// login, and merges for any other.
func merge(builtIn, server Catalog, only bool) Catalog {
	server = withOrigin(server, Provider)
	if only || slices.ContainsFunc(server.Models, func(e Info) bool { return e.Visibility == "list" }) {
		return server
	}
	out := withOrigin(builtIn, Bundled)
	for _, e := range server.Models {
		if i := slices.IndexFunc(out.Models, func(b Info) bool { return b.Slug == e.Slug }); i >= 0 {
			out.Models[i] = e
		} else {
			out.Models = append(out.Models, e)
		}
	}
	return out
}

// unique says no to a provider's catalog with two entries of one name:
// which would a request get? Codex says the same.
func unique(c Catalog) error {
	seen := map[string]bool{}
	for _, e := range c.Models {
		if seen[e.Slug] {
			return errors.New("model catalog must contain unique, non-empty model slugs")
		}
		seen[e.Slug] = true
	}
	return nil
}

// withOrigin is a copy of c, each entry's Origin o.
func withOrigin(c Catalog, o Origin) Catalog {
	out := copyCatalog(c)
	for i := range out.Models {
		out.Models[i].Origin = o
	}
	return out
}

func copyCatalog(c Catalog) Catalog {
	out := Catalog{Models: slices.Clone(c.Models)}
	for i := range out.Models {
		out.Models[i] = out.Models[i].clone()
	}
	return out
}
