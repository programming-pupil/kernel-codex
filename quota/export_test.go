package quota

import (
	"testing"
	"time"
)

// Patient has every reply wait as long as d for the file, until t is done.
func Patient(t *testing.T, d time.Duration) {
	was := patience
	patience = d
	t.Cleanup(func() { patience = was })
}
