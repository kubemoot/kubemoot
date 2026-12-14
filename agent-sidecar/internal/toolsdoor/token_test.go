package toolsdoor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const bearerHeader = "Authorization"

// gatewayThatRecords answers the list and the call and remembers each request's Authorization header.
func gatewayThatRecords(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get(bearerHeader))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"tools":[],"isError":false,"content":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
}

func TestTheDoorPresentsTheGatewayTokenOnTheListAndOnEveryCall(t *testing.T) {
	srv, seen := gatewayThatRecords(t)
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := New(Config{Gateway: srv.URL, TokenFile: file}, nil, nil)
	if _, err := d.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.call(context.Background(), "", "search", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.call(context.Background(), "", "search", nil, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /tools Bearer first", "POST /tools/search/call Bearer first", "POST /tools/search/call Bearer second"}
	if got := seen(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("requests = %v, want %v (the renewed token is read again, with no restart)", got, want)
	}
}

func TestADoorWithNoTokenFileSendsNoneAndAnUnreadableFileFailsTheRequest(t *testing.T) {
	srv, seen := gatewayThatRecords(t)
	if _, err := New(Config{Gateway: srv.URL}, nil, nil).List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := seen(); len(got) != 1 || got[0] != "GET /tools " {
		t.Errorf("a door with no token file sends no Authorization header: %v", got)
	}
	d := New(Config{Gateway: srv.URL, TokenFile: filepath.Join(t.TempDir(), "absent")}, nil, nil)
	if _, err := d.List(context.Background()); err == nil || !strings.Contains(err.Error(), "token file") {
		t.Errorf("list error = %v", err)
	}
	if _, isErr, err := d.call(context.Background(), "", "search", nil, nil); err == nil || !isErr {
		t.Errorf("a call with an unreadable token file fails: %v %v", isErr, err)
	}
	if got := seen(); len(got) != 1 {
		t.Errorf("an unreadable token never reaches the gateway: %v", got)
	}
}
