package dialect

import "sync"

// Memory is what is known of the server a session talks to: what it does not read. It grows,
// as the server says so. It is for one session, and one server.
type Memory struct {
	mu  sync.Mutex
	not Set
	// Learned, if not nil, hears of a kind that the server has just said it does not read,
	// once for each: n of it were in the request. err is what it said.
	Learned func(k Set, n int, err error)
}

// Knowing is a Memory that begins with not.
func Knowing(not Set) *Memory { return &Memory{not: not} }

// Not is what the server does not read, for all that is known.
func (m *Memory) Not() Set {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.not
}

// Learn takes note that it does not read k either.
func (m *Memory) Learn(k Set, n int, err error) {
	m.mu.Lock()
	known := m.not.Has(k)
	m.not |= k
	m.mu.Unlock()
	if !known && m.Learned != nil {
		m.Learned(k, n, err)
	}
}
