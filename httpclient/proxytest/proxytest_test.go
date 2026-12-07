package proxytest

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
)

func TestNoNetwork(t *testing.T) {
	if noNetwork != apitest.NoNetwork {
		t.Errorf("noNetwork = %s, apitest.NoNetwork = %s", noNetwork, apitest.NoNetwork)
	}
}
