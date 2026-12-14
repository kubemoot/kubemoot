package conformance_test

import (
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/conformance"
)

// TestEndpoint holds a running store to the contract: set KUBEMOOT_CONFORMANCE_STORE_URL and the caller
// variables (see env.go). A third party runs it against a replacement or an adopted memory service.
func TestEndpoint(t *testing.T) {
	cfg, set, err := conformance.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if !set {
		t.Skip(conformance.EnvURL + " is not set")
	}
	conformance.Run(t, cfg)
}
