package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/config"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// TestServeAnswersAndStopsWithItsContext covers the server's lifecycle: it
// serves until the context ends, then returns without an error.
func TestServeAnswersAndStopsWithItsContext(t *testing.T) {
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	go func() { done <- serve(ctx, config.Settings{Addr: addr}, h) }()
	var status int
	for i := 0; i < 100 && status == 0; i++ {
		if resp, err := http.Get("http://" + addr); err == nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if status != http.StatusNoContent {
		t.Fatalf("the server did not answer: %d", status)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a clean stop is not an error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not stop")
	}
}

func TestServeReportsAnAddressInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	err = serve(context.Background(), config.Settings{Addr: ln.Addr().String()}, http.NotFoundHandler())
	if err == nil {
		t.Fatal("a port that is taken is an error")
	}
}

func TestNewVerifierNeedsItsRegistry(t *testing.T) {
	if _, err := newVerifier("/nonexistent/callers.json"); err == nil {
		t.Fatal("a missing registry is an error: the store refuses to start without one")
	}
}
