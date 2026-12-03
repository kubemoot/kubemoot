package tokenstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"

	"github.com/kubemoot/kubemoot/crew-liaison/internal/tokenstore"
	"github.com/kubemoot/kubemoot/operator/pkg/prodbus"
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

// roundTrip does the liaison's work in one purpose's bucket under the production profile: a value with a
// time to live, read back, listed, and deleted. A permission violation or a refused time to live fails it.
func roundTrip(t *testing.T, pb *prodbus.ProdBus, purpose string) {
	t.Helper()
	be, ctx := liaisonStore(t, pb, purpose), context.Background()
	if _, err := be.Put(ctx, "g", "n", []byte("v"), time.Minute, tokenstore.MustNotExist); err != nil {
		t.Fatalf("put with a time to live: %v; violations %v", err, pb.Violations())
	}
	if e, err := be.Get(ctx, "g", "n"); err != nil || string(e.Value) != "v" {
		t.Fatalf("get: %v %v; violations %v", e, err, pb.Violations())
	}
	if names, err := be.Names(ctx, "g"); err != nil || len(names) != 1 {
		t.Fatalf("names: %v %v; violations %v", names, err, pb.Violations())
	}
	if groups, err := be.Groups(ctx); err != nil || len(groups) != 1 {
		t.Fatalf("groups: %v %v; violations %v", groups, err, pb.Violations())
	}
	if err := be.Delete(ctx, "g", "n"); err != nil {
		t.Fatalf("delete: %v; violations %v", err, pb.Violations())
	}
	if v := pb.Violations(); len(v) > 0 {
		t.Fatalf("the liaison profile refused: %v", v)
	}
}

// The bucket the operator provisions for the liaison's tokens purpose is kubemoot_liaison_tokens, the one
// its profile grants, with a per-message time to live.
func TestTheLiaisonDoesItsWorkInItsProvisionedBucketUnderItsProductionProfile(t *testing.T) {
	roundTrip(t, prodbus.StartProdBus(t), "tokens")
}

// The liaison asks for the buckets of its two other purposes, "door" and "accounts"; the operator
// provisions kubemoot_liaison_door and kubemoot_liaison_accounts and the profile grants them, and the
// liaison creates nothing.
func TestTheLiaisonsDoorAndAccountsPurposesNeedBucketsTheOperatorProvisions(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	for _, purpose := range []string{"door", "accounts"} {
		t.Run(purpose, func(t *testing.T) { roundTrip(t, pb, purpose) })
	}
}
