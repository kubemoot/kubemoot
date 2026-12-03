package liaison

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/catransport/catest"
)

func TestTheGatewayClientUsesHTTPSAtTheMootDoorAndTrustsOnlyTheCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	g, err := NewGatewayWithCA(catest.WriteCA(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	g.WithDoors(fixedDoors{"crew-ns": "http://moot-door.crew-ns.svc.cluster.local"})
	if got, err := g.crewURL(context.Background(), "crew-ns", "pilot"); err != nil ||
		got != "https://moot-door.crew-ns.svc.cluster.local/api/v1/discussions/pilot" {
		t.Fatalf("base URL %q %v", got, err)
	}
	if code, err := catest.Get(t, g.client.Transport, srv.URL); err != nil || code != http.StatusNotFound {
		t.Fatalf("a gateway signed by the trusted CA: %d %v", code, err)
	}
	other, err := NewGatewayWithCA(catest.UnrelatedCA(t))
	if err != nil {
		t.Fatal(err)
	}
	if code, err := catest.Get(t, other.client.Transport, srv.URL); err == nil {
		t.Fatalf("an untrusted gateway certificate was accepted (status %d)", code)
	}
}

func TestTheGatewayClientRefusesAnUnusableCAFile(t *testing.T) {
	if _, err := NewGatewayWithCA("/nonexistent/ca.crt"); err == nil {
		t.Fatal("a missing CA file was accepted")
	}
}
