package contract

import (
	"errors"
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// RunPinned checks that a Moot's embedding dimension is pinned at creation:
// opening the same data again with another dimension is refused, and with the
// same dimension is accepted. open opens the backend's one data set with cfg.
func RunPinned(t *testing.T, open func(cfg store.Config) (store.Store, error)) {
	cfg := store.Config{HashKey: []byte("contract-test-key-0123456789"), VectorDim: Dim}
	first, err := open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	again, err := open(cfg)
	if err != nil {
		t.Fatalf("the same dimension must open: %v", err)
	}
	defer func() { _ = again.Close() }()
	cfg.VectorDim = Dim + 1
	if s, err := open(cfg); !errors.Is(err, store.ErrDimensionPinned) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("another dimension must be refused as pinned, got %v", err)
	}
	if caps := first.Capabilities(); caps.VectorDim != Dim {
		t.Fatalf("capabilities declare the pinned dimension: %+v", caps)
	}
}
