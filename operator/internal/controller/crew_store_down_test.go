package controller

import (
	"context"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// storeDown reads the store Deployment's state: a missing Deployment or one without an available replica
// is down, one with an available replica is up.
func TestAStoreIsDownUnlessItsDeploymentHasAnAvailableReplica(t *testing.T) {
	down := availableStore("ns")
	down.Status.AvailableReplicas = 0
	cases := []struct {
		name    string
		objects []client.Object
		wantWhy bool
	}{
		{"no Deployment", nil, true},
		{"no available replica", []client.Object{down}, true},
		{"one available replica", []client.Object{availableStore("ns")}, false},
		{"a live store in another namespace", []client.Object{availableStore("other")}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl := fake.NewClientBuilder().WithScheme(raceScheme(t)).WithObjects(c.objects...).Build()
			why, err := (&CrewReconciler{Client: cl}).storeDown(context.Background(), "ns")
			if err != nil {
				t.Fatal(err)
			}
			if (why != "") != c.wantWhy {
				t.Fatalf("storeDown said %q, want a reason: %v", why, c.wantWhy)
			}
		})
	}
}
