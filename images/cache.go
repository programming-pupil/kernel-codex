package images

import (
	"crypto/sha256"
	"slices"
	"sync"
)

// A picture is prepared at least twice: by the tool that opens it, which
// must tell the model if it cannot be, and as it goes into the history,
// where every picture is, whoever it comes from. The second time should
// cost nothing. Codex keeps as many (IMAGE_CACHE in utils/image/src/lib.rs):
// 32, of 64 MiB in all.
const (
	cacheEntries = 32
	cacheBytes   = 64 << 20
)

type cacheKey struct {
	sum    [sha256.Size]byte
	budget Budget
}

func keyOf(b []byte, budget Budget) cacheKey { return cacheKey{sha256.Sum256(b), budget} }

// cache keeps the pictures prepared last, the one used longest ago first.
type cache struct {
	mu    sync.Mutex
	order []cacheKey
	kept  map[cacheKey]*Prepared
	bytes int
}

var prepared cache

func (c *cache) get(k cacheKey) *Prepared {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.kept[k]
	if p != nil {
		i := slices.Index(c.order, k)
		c.order = append(slices.Delete(c.order, i, i+1), k)
	}
	return p
}

func (c *cache) put(k cacheKey, p *Prepared) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(p.Bytes) > cacheBytes || c.kept[k] != nil {
		return
	}
	if c.kept == nil {
		c.kept = map[cacheKey]*Prepared{}
	}
	c.kept[k] = p
	c.order = append(c.order, k)
	c.bytes += len(p.Bytes)
	for len(c.order) > cacheEntries || c.bytes > cacheBytes {
		old := c.order[0]
		c.bytes -= len(c.kept[old].Bytes)
		delete(c.kept, old)
		c.order = c.order[1:]
	}
}
