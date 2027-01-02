package session

import "sync"

// Lesson 120: what there is to say of the sandbox that the commands run in, the user is told as a Warning, and once: that
// a file is shut to them, they have written themselves, and a test that wants it is run twenty times in a session.

// toldOnce is what somebody has been told.
type toldOnce struct {
	mu   sync.Mutex
	said map[string]bool
}

// first says whether it is for the first time that they are told s.
func (t *toldOnce) first(s string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.said[s] {
		return false
	}
	if t.said == nil {
		t.said = map[string]bool{}
	}
	t.said[s] = true
	return true
}
