package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDevStoreServesTheProbes(t *testing.T) {
	signer, _, err := devDoor()
	if err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		devMux(h, signer).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d, want 200", path, rec.Code)
		}
	}
}
