package controller

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// storeDown reads the store Deployment's state: a missing Deployment, or one whose rollout gave up, is down.
// One that is starting (no available replica yet) or available is not.
func TestAStoreIsDownOnlyInATerminalState(t *testing.T) {
	progressing := func(status corev1.ConditionStatus, reason string) *appsv1.Deployment {
		d := availableStore("ns")
		d.Status.AvailableReplicas = 0
		d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: status, Reason: reason}}
		return d
	}
	cases := []struct {
		name    string
		objects []client.Object
		wantWhy bool
	}{
		{"no Deployment", nil, true},
		{"rollout exceeded its deadline", []client.Object{progressing(corev1.ConditionFalse, "ProgressDeadlineExceeded")}, true},
		{"starting, no available replica", []client.Object{progressing(corev1.ConditionTrue, "ReplicaSetUpdated")}, false},
		{"no conditions yet", []client.Object{progressing(corev1.ConditionTrue, "x").DeepCopy()}, false},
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
