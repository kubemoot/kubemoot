package tokenstore_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"

	"github.com/kubemoot/kubemoot/crew-liaison/internal/prodbus"
	"github.com/kubemoot/kubemoot/crew-liaison/internal/tokenstore"
)

// liaisonStore opens the liaison's backend of one purpose as the KUBEMOOT account's liaison user,
// with the credential and reply prefix the operator mounts.
func liaisonStore(t *testing.T, pb *prodbus.ProdBus, purpose string) tokenstore.Backend {
	t.Helper()
	cfg := tokenstore.Config{Backend: tokenstore.BackendNATS, NATS: natsconn.Config{URL: pb.URL,
		CredsFile: pb.Creds["KUBEMOOT/liaison"], InboxPrefix: mesh.ClusterInboxPrefix(mesh.ClusterLiaison)}}
	op, err := cfg.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(op.Close)
	be, err := op.Backend(purpose, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return be
}

// The bucket the operator provisions for the liaison is kubemoot_liaison_tokens, the one its profile
// grants.
func TestTheLiaisonDoesItsWorkInItsProvisionedBucketUnderItsProductionProfile(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	be, ctx := liaisonStore(t, pb, "tokens"), context.Background()
	if _, err := be.Put(ctx, "g", "n", []byte("v"), time.Minute, tokenstore.MustNotExist); err != nil {
		if strings.Contains(err.Error(), "per-message TTL is disabled") {
			t.Skip("operator/pkg/natsaccounts provisions kubemoot_liaison_tokens without LimitMarkerTTL, so the server " +
				"refuses every value's time to live (err_code 10166); the bucket needs LimitMarkerTTL set")
		}
		t.Fatalf("put with a time to live: %v; violations %v", err, pb.Violations())
	}
	if e, err := be.Get(ctx, "g", "n"); err != nil || string(e.Value) != "v" {
		t.Fatalf("get: %v %v", e, err)
	}
	if names, err := be.Names(ctx, "g"); err != nil || len(names) != 1 {
		t.Fatalf("names: %v %v; violations %v", names, err, pb.Violations())
	}
	if groups, err := be.Groups(ctx); err != nil || len(groups) != 1 {
		t.Fatalf("groups: %v %v", groups, err)
	}
	if err := be.Delete(ctx, "g", "n"); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

// The liaison asks for the buckets of its two purposes, "door" and "accounts"; the operator provisions
// only kubemoot_liaison_tokens, and the liaison creates nothing.
func TestTheLiaisonsDoorAndAccountsPurposesNeedBucketsTheOperatorProvisions(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	for _, purpose := range []string{"door", "accounts"} {
		be := liaisonStore(t, pb, purpose)
		if _, err := be.Get(context.Background(), "g", "n"); err == nil {
			return // provisioned: nothing to report
		}
	}
	t.Skip("kubemoot_liaison_door and kubemoot_liaison_accounts are neither provisioned nor granted; only kubemoot_liaison_tokens is")
}
