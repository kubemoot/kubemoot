package liaison

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A liaison whose state connection is down is not ready, and is ready again when it reconnects.
func TestReadinessFollowsTheStateConnection(t *testing.T) {
	f := newFakeGateway()
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	up := true
	svc.WithReady(func() bool { return up })
	srv := httptest.NewServer(NewHandler(svc, "s3cret"))
	defer srv.Close()

	for _, tc := range []struct {
		name string
		up   bool
		want int
	}{{"connected", true, http.StatusOK}, {"disconnected", false, http.StatusServiceUnavailable}, {"reconnected", true, http.StatusOK}} {
		up = tc.up
		resp, err := http.Get(srv.URL + "/ready")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: /ready answered %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
}

func TestAServiceWithNoReadyCheckIsReady(t *testing.T) {
	f := newFakeGateway()
	defer f.srv.Close()
	srv := httptest.NewServer(NewHandler(newTestService(t, f, 1), ""))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/ready")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/ready answered %d", resp.StatusCode)
	}
}
