//go:build !unix

package quota_test

import "testing"

func sitOn(t *testing.T, _ string) { t.Skip("no flock here") }
