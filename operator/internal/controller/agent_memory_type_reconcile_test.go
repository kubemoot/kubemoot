package controller

import (
	"context"
	"strings"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestReconcileOfAStoredRedisMemoryTypeStopsEarlyAfterMovingItToTheDefault(t *testing.T) {
	agent := memoryTypeAgent(&kubemootv1alpha1.MemoryConfig{Type: memoryTypeRemoved})
	r, rec, cli := memoryTypeEnv(t, agent)
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(agent)})
	if err != nil || res.RequeueAfter != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	got := &kubemootv1alpha1.Agent{}
	if err := cli.Get(context.Background(), client.ObjectKeyFromObject(agent), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Memory.Type != memoryTypeDefault {
		t.Errorf("type: %s", got.Spec.Memory.Type)
	}
	select {
	case e := <-rec.Events:
		if !strings.Contains(e, "Warning") || !strings.Contains(e, reasonMemoryTypeRemoved) {
			t.Errorf("event: %s", e)
		}
	default:
		t.Error("a Warning event is recorded")
	}
	deployments := &appsv1.DeploymentList{}
	if err := cli.List(context.Background(), deployments); err != nil {
		t.Fatal(err)
	}
	if len(deployments.Items) != 0 {
		t.Errorf("the early return creates no Deployment: %d", len(deployments.Items))
	}
}
