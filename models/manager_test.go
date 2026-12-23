package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 34.

// entry is a catalog entry with what ParseCatalog requires.
func srvEntry(slug, visibility string, efforts ...string) string {
	levels := make([]string, len(efforts))
	for i, e := range efforts {
		levels[i] = fmt.Sprintf(`{"effort":%q,"description":""}`, e)
	}
	return fmt.Sprintf(`{"slug":%q,"display_name":%q,"visibility":%q,"priority":1,"supported_in_api":true,`+
		`"supported_reasoning_levels":[%s],"support_verbosity":false,"shell_type":"shell_command",`+
		`"truncation_policy":{"mode":"tokens","limit":10000},"context_window":1000}`,
		slug, slug, visibility, strings.Join(levels, ","))
}

func catalogJSON(entries ...string) []byte {
	return []byte(`{"models":[` + strings.Join(entries, ",") + `]}`)
}

// server is a fake Source.Fetch: each fetch answers with reply(n), n from
// 1, and is counted.
type server struct {
	n     atomic.Int32
	reply func(ctx context.Context, n int) (*codexapi.ModelsReply, error)
}

func (s *server) fetch(ctx context.Context, version string) (*codexapi.ModelsReply, error) {
	if version != ClientVersion {
		return nil, fmt.Errorf("client_version %q", version)
	}
	return s.reply(ctx, int(s.n.Add(1)))
}

func serving(body []byte, etag string) *server {
	return &server{reply: func(context.Context, int) (*codexapi.ModelsReply, error) {
		return &codexapi.ModelsReply{Body: body, ETag: etag}, nil
	}}
}

func slugs(c Catalog) []string {
	var out []string
	for _, e := range c.Models {
		out = append(out, e.Slug)
	}
	return out
}

// The cache: used while fresh, for the same client version and identity
// only; renewed past half its TTL only; a refused entry is never used.
// The clock is synctest's: five minutes go by in no time, exactly.
func TestFileCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &FileCache{Path: filepath.Join(t.TempDir(), "home", CacheFile)}
		if _, why := c.Load(ClientVersion, "id"); why != "no cache yet" {
			t.Fatalf("no file: %q", why)
		}
		e := CacheEntry{FetchedAt: time.Now(), ETag: `"v1"`, ClientVersion: ClientVersion, Identity: "id",
			Models: json.RawMessage(`[` + srvEntry("m", "list") + `]`)}
		if err := c.Store(e); err != nil {
			t.Fatal(err)
		}
		if got, why := c.Load(ClientVersion, "id"); why != "" || got.ETag != `"v1"` {
			t.Fatalf("fresh: %q, %+v", why, got)
		}
		for _, tc := range []struct{ version, identity, want string }{
			{"0.171.0", "id", `for client version "0.172.0", not "0.171.0"`},
			{ClientVersion, "another", "fetched by another provider or key"},
		} {
			if _, why := c.Load(tc.version, tc.identity); why != tc.want {
				t.Errorf("%s %s: %q, want %q", tc.version, tc.identity, why, tc.want)
			}
		}

		time.Sleep(2 * time.Minute) // under half the TTL: nothing to renew
		if err := c.Renew(ClientVersion, "id", `"v1"`); err != nil {
			t.Fatal(err)
		}
		if got, _ := c.read(); !got.FetchedAt.Equal(e.FetchedAt) {
			t.Fatalf("renewed at 2 minutes: %v", got.FetchedAt)
		}
		time.Sleep(time.Minute)                  // 3 minutes: past half
		_ = c.Renew(ClientVersion, "id", `"v0"`) // another ETag: not this entry's version
		if got, _ := c.read(); !got.FetchedAt.Equal(e.FetchedAt) {
			t.Fatal("renewed for another ETag")
		}
		if err := c.Renew(ClientVersion, "id", `"v1"`); err != nil {
			t.Fatal(err)
		}
		renewed := time.Now()
		time.Sleep(4 * time.Minute) // 7 minutes after the fetch, 4 after the renewal
		if _, why := c.Load(ClientVersion, "id"); why != "" {
			t.Fatalf("renewed, then 4 minutes: %q", why)
		}
		time.Sleep(time.Minute + time.Second)
		if _, why := c.Load(ClientVersion, "id"); why != "stale: fetched 5m1s ago, TTL 5m0s" {
			t.Fatalf("5m1s after the renewal at %v: %q", renewed, why)
		}

		if err := c.Store(e); err != nil {
			t.Fatal(err)
		}
		if err := c.Invalidate(ClientVersion, "id"); err != nil {
			t.Fatal(err)
		}
		if _, why := c.Load(ClientVersion, "id"); why != "the server refused the last fetch" {
			t.Fatalf("invalidated: %q", why)
		}
		if err := os.WriteFile(c.Path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, why := c.Load(ClientVersion, "id"); !strings.HasPrefix(why, "unreadable: ") {
			t.Fatalf("a broken file: %q", why)
		}
		files, _ := os.ReadDir(filepath.Dir(c.Path))
		if len(files) != 1 {
			t.Fatalf("files left: %v", files)
		}
	})
}

// A session starts with OnlineIfUncached: the first fetches and fills the
// cache; a second start within the TTL reads the cache and asks nothing;
// past the TTL it asks again; another key asks again at once.
func TestManagerCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := serving(catalogJSON(srvEntry("gpt-new", "list", "low", "high")), `"v1"`)
		cache := &FileCache{Path: filepath.Join(t.TempDir(), CacheFile)}
		start := func(identity string) *Manager {
			m := NewManager(Source{Fetch: srv.fetch, Identity: identity}, cache)
			if err := m.Refresh(context.Background(), OnlineIfUncached); err != nil {
				t.Fatal(err)
			}
			return m
		}
		m := start("key-1")
		if st := m.Status(); st.From != FromServer || st.ETag != `"v1"` || srv.n.Load() != 1 {
			t.Fatalf("first start: %+v, %d fetches", st, srv.n.Load())
		}
		time.Sleep(4 * time.Minute)
		m = start("key-1")
		if st := m.Status(); st.From != FromCache || srv.n.Load() != 1 {
			t.Fatalf("4 minutes on: %+v, %d fetches", st, srv.n.Load())
		}
		if got := slugs(m.Catalog()); len(got) != 1 || got[0] != "gpt-new" {
			t.Fatalf("catalog %v", got)
		}
		time.Sleep(2 * time.Minute)
		m = start("key-1")
		if st := m.Status(); st.From != FromServer || !strings.HasPrefix(st.CacheMiss, "stale") || srv.n.Load() != 2 {
			t.Fatalf("6 minutes on: %+v, %d fetches", st, srv.n.Load())
		}
		start("key-2")
		if srv.n.Load() != 3 {
			t.Fatalf("another key: %d fetches", srv.n.Load())
		}
		if err := m.Refresh(context.Background(), Offline); err != nil || srv.n.Load() != 3 {
			t.Fatalf("Offline fetched: %v, %d", err, srv.n.Load())
		}
	})
}

// A fetch that fails keeps what there was: the built-in catalog at first,
// the server's last one after. One that takes too long ends at
// FetchTimeout, and the session goes on without it.
func TestManagerFetchFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		builtIn := len(BundledCatalog().Models)
		srv := &server{reply: func(ctx context.Context, n int) (*codexapi.ModelsReply, error) {
			switch n {
			case 1:
				return nil, &codexapi.APIError{StatusCode: http.StatusBadGateway, Message: "upstream"}
			case 2:
				return &codexapi.ModelsReply{Body: catalogJSON(srvEntry("gpt-new", "list"))}, nil
			case 3:
				return &codexapi.ModelsReply{Body: []byte(`<html>`)}, nil
			}
			<-ctx.Done() // a server that never answers
			return nil, ctx.Err()
		}}
		m := NewManager(Source{Fetch: srv.fetch, Identity: "id"}, nil)
		err := m.Refresh(context.Background(), Online)
		var ae *codexapi.APIError
		if !errors.As(err, &ae) || len(m.Catalog().Models) != builtIn || m.Status().From != FromBuiltIn {
			t.Fatalf("a 502: %v, %d models, %+v", err, len(m.Catalog().Models), m.Status())
		}
		if err := m.Refresh(context.Background(), Online); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []string{"not JSON", "never answers"} {
			start := time.Now()
			err := m.Refresh(context.Background(), Online)
			if err == nil || m.Status().From != FromServer || slugs(m.Catalog())[0] != "gpt-new" {
				t.Fatalf("%s: %v, %+v", tc, err, m.Status())
			}
			if tc == "never answers" && (!errors.Is(err, context.DeadlineExceeded) || time.Since(start) != FetchTimeout) {
				t.Fatalf("%s: %v after %v", tc, err, time.Since(start))
			}
		}
	})
}

// The server's list and the built-in one: a list with a model for the
// picker is all there is; one with none only adds, an entry of the same
// name replacing the built-in one. Each entry says where it came from.
func TestMerge(t *testing.T) {
	builtIn := BundledCatalog()
	first := builtIn.Models[0].Slug
	only := merge(builtIn, mustParse(t, catalogJSON(srvEntry("gpt-new", "list"))), false)
	if got := slugs(only); len(got) != 1 || got[0] != "gpt-new" || only.Models[0].Origin != Provider {
		t.Fatalf("a list for the picker: %v", got)
	}
	added := merge(builtIn, mustParse(t, catalogJSON(srvEntry("gpt-hidden", "hide"), srvEntry(first, "hide", "low"))), false)
	if len(added.Models) != len(builtIn.Models)+1 {
		t.Fatalf("hidden models only: %d, want %d", len(added.Models), len(builtIn.Models)+1)
	}
	if e := added.Models[0]; e.Slug != first || e.Origin != Provider || e.ContextWindow != 1000 {
		t.Fatalf("the same name: %+v", e)
	}
	if e := added.Models[1]; e.Origin != Bundled {
		t.Fatalf("a built-in one: %s from %v", e.Slug, e.Origin)
	}
	if e := added.Models[len(added.Models)-1]; e.Slug != "gpt-hidden" || e.Origin != Provider {
		t.Fatalf("the new one, last: %+v", e)
	}
	if got := merge(builtIn, mustParse(t, catalogJSON(srvEntry("x", "hide"))), true); len(got.Models) != 1 {
		t.Fatalf("Only: %v", slugs(got))
	}
}

func mustParse(t *testing.T, b []byte) Catalog {
	t.Helper()
	c, err := ParseCatalog(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A provider's own catalog (Only): nothing built in; a model by its exact
// name; two entries of one name refused; a 403 empties it, here and in
// the cache, so the next start asks again instead of using the old list.
func TestManagerOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deny := false
		srv := &server{reply: func(_ context.Context, n int) (*codexapi.ModelsReply, error) {
			if deny {
				return nil, &codexapi.APIError{StatusCode: http.StatusForbidden, Message: "no"}
			}
			if n == 2 {
				return &codexapi.ModelsReply{Body: catalogJSON(srvEntry("a", "list"), srvEntry("a", "list"))}, nil
			}
			return &codexapi.ModelsReply{Body: catalogJSON(srvEntry("corp-large", "list"))}, nil
		}}
		cache := &FileCache{Path: filepath.Join(t.TempDir(), CacheFile)}
		src := Source{Fetch: srv.fetch, Identity: "id", Only: true}
		m := NewManager(src, cache)
		if len(m.Catalog().Models) != 0 || m.Status().From != FromNothing {
			t.Fatalf("before a fetch: %d models", len(m.Catalog().Models))
		}
		if err := m.Refresh(context.Background(), Online); err != nil {
			t.Fatal(err)
		}
		if e := m.Lookup("corp-large"); e.Origin != Provider {
			t.Fatalf("exact name: %v", e.Origin)
		}
		if e := m.Lookup("corp-large-2"); e.Origin != Synthetic {
			t.Fatalf("a longer name found %s: a provider's names are exact", e.Slug)
		}
		if err := m.Refresh(context.Background(), Online); err == nil || !strings.Contains(err.Error(), "unique") {
			t.Fatalf("two entries of one name: %v", err)
		}
		deny = true
		if err := m.Refresh(context.Background(), Online); err == nil || m.Status().From != FromRejected ||
			len(m.Catalog().Models) != 0 {
			t.Fatalf("a 403: %v, %+v", err, m.Status())
		}
		if _, why := cache.Load(ClientVersion, "id"); why != "the server refused the last fetch" {
			t.Fatalf("the cache after a 403: %q", why)
		}
		deny = false
		fetched := srv.n.Load()
		m = NewManager(src, cache)
		if err := m.Refresh(context.Background(), OnlineIfUncached); err != nil || srv.n.Load() != fetched+1 {
			t.Fatalf("the next start: %v, %d fetches", err, srv.n.Load()-fetched)
		}
	})
}

// Refreshes at the same time make one fetch: the others wait for it and
// get what it got. One that gives up does not end it for the others. The
// server holds the catalog back until every refresh waits (synctest.Wait:
// no sleep, no guess at how long they take to get there).
func TestManagerOneFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		srv := &server{reply: func(ctx context.Context, n int) (*codexapi.ModelsReply, error) {
			<-release
			return &codexapi.ModelsReply{Body: catalogJSON(srvEntry(fmt.Sprintf("m%d", n), "list"))}, nil
		}}
		m := NewManager(Source{Fetch: srv.fetch, Identity: "id"}, nil)
		const n = 8
		var wg sync.WaitGroup
		errs := make(chan error, n)
		gaveUp, cancel := context.WithCancel(context.Background())
		for i := range n {
			wg.Go(func() {
				ctx := context.Background()
				if i == 0 {
					ctx = gaveUp
				}
				errs <- m.Refresh(ctx, Online)
			})
		}
		synctest.Wait() // all eight wait: for the server, or for the fetch under way
		cancel()        // the first one gives up
		synctest.Wait()
		close(release)
		wg.Wait()
		close(errs)
		canceled := 0
		for err := range errs {
			if errors.Is(err, context.Canceled) {
				canceled++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if got := srv.n.Load(); got != 1 {
			t.Fatalf("%d fetches for %d refreshes at once, want 1", got, n)
		}
		if canceled != 1 || slugs(m.Catalog())[0] != "m1" {
			t.Fatalf("%d gave up, catalog %v", canceled, slugs(m.Catalog()))
		}
	})
}

// The ETag a reply comes with: the one in hand renews the cache, past half
// its TTL, and fetches nothing; another one fetches. Watchers hear of the
// fetch, not of a catalog read from the cache.
func TestManagerETag(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		etag := `"v1"`
		srv := &server{reply: func(context.Context, int) (*codexapi.ModelsReply, error) {
			return &codexapi.ModelsReply{Body: catalogJSON(srvEntry("gpt-new", "list")), ETag: etag}, nil
		}}
		cache := &FileCache{Path: filepath.Join(t.TempDir(), CacheFile)}
		src := Source{Fetch: srv.fetch, Identity: "id"}
		if err := NewManager(src, cache).Refresh(context.Background(), Online); err != nil {
			t.Fatal(err)
		}
		m := NewManager(src, cache)
		heard := 0
		stop := m.Watch(func() { heard++ })
		defer stop()
		if err := m.Refresh(context.Background(), OnlineIfUncached); err != nil || heard != 0 {
			t.Fatalf("from the cache: %v, heard %d", err, heard)
		}
		time.Sleep(3 * time.Minute)
		if err := m.SawETag(context.Background(), `"v1"`); err != nil || srv.n.Load() != 1 {
			t.Fatalf("the same ETag: %v, %d fetches", err, srv.n.Load())
		}
		time.Sleep(4 * time.Minute) // 7 minutes after the fetch, 4 after the renewal
		if _, why := cache.Load(ClientVersion, "id"); why != "" {
			t.Fatalf("renewed: %q", why)
		}
		etag = `"v2"`
		if err := m.SawETag(context.Background(), `"v2"`); err != nil || srv.n.Load() != 2 || heard != 1 {
			t.Fatalf("a new ETag: %v, %d fetches, heard %d", err, srv.n.Load(), heard)
		}
		if st := m.Status(); st.ETag != `"v2"` || st.From != FromServer {
			t.Fatalf("status %+v", st)
		}
	})
}
