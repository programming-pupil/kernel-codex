package config

// Lesson 21: a program that runs for days, one that serves sessions to an
// editor say, loads the config again for each new session; meanwhile the
// admin changes the bundle on the config server now and then. BundleCache
// keeps the bundle, fetched once, and refreshes it in the background:
// every RefreshInterval, or, while the first fetch has timed out, every
// TimeoutRetryInterval till one gets through. A refresh that fails keeps
// the bundle there is: the admin's rules do not drop away for a network
// that is down. What a refresh gets is for the loads after it: a session
// keeps what it loaded. Codex's cloud config service does the same
// (refresh_cache_in_background, publish_refresh_result, cloud-config/src/
// service.rs); it keeps the bundle in a file besides, for the next start.

import (
	"context"
	"errors"
	"sync"
	"time"
)

// RefreshInterval is how often BundleCache fetches the bundle again.
// Codex's is 15 minutes too.
const RefreshInterval = 15 * time.Minute

// TimeoutRetryInterval is how soon BundleCache tries again after the first
// fetch timed out: the program waited long enough as it started. Codex's
// is 5 seconds too.
const TimeoutRetryInterval = 5 * time.Second

// BundleCache keeps the bundle of a config server for a program that
// loads the config again and again: Options.Fetch = c.Fetch. Run refreshes
// it. It is safe for use by many goroutines.
type BundleCache struct {
	fetch func(baseURL string) (*Bundle, error)

	mu      sync.Mutex
	started bool   // the first Fetch has fetched
	url     string // the server's base URL, as the first Fetch got it
	bundle  *Bundle
	err     error // why there is no bundle; nil if there is one
}

// NewBundleCache makes a cache that fetches with fetch: FetchBundle, with a
// client and its timeout, for a real server.
func NewBundleCache(fetch func(baseURL string) (*Bundle, error)) *BundleCache {
	return &BundleCache{fetch: fetch}
}

// Fetch is the bundle of the server at baseURL: the first call fetches it,
// and the loads that come meanwhile wait for that one; the next calls get
// the latest the cache has. If there is none, the error says why, and
// Load fails, as with no cache. A server at another URL is fetched each
// time, not kept: the requirements named another one since.
func (c *BundleCache) Fetch(baseURL string) (*Bundle, error) {
	c.mu.Lock()
	if !c.started {
		c.started, c.url = true, baseURL
		c.bundle, c.err = c.fetch(baseURL)
	}
	b, err, url := c.bundle, c.err, c.url
	c.mu.Unlock()
	if baseURL != url {
		return c.fetch(baseURL)
	}
	return b, err
}

// Run refreshes the bundle till ctx ends. A refresh that gets a bundle
// puts it in place of the one there; one that fails keeps it, and, if
// there is none, keeps why.
func (c *BundleCache) Run(ctx context.Context) {
	for {
		c.mu.Lock()
		url, wait := c.url, RefreshInterval
		if timedOut(c.err) {
			wait = TimeoutRetryInterval
		}
		c.mu.Unlock()
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		if url == "" { // no load has asked for it yet
			continue
		}
		b, err := c.fetch(url)
		c.mu.Lock()
		switch {
		case err == nil:
			c.bundle, c.err = b, nil
		case c.bundle == nil:
			c.err = err
		}
		c.mu.Unlock()
	}
}

// timedOut reports whether err is a timeout's: the client gave up waiting.
func timedOut(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
