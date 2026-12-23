package controller

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const otherFinalizer = "example.com/hold"

func finalizedAgent(deleting bool, finalizers ...string) *kubemootv1alpha1.Agent {
	agent := memoryTypeAgent(nil)
	agent.Finalizers = finalizers
	if deleting {
		now := metav1.NewTime(time.Now())
		agent.DeletionTimestamp = &now
	}
	return agent
}

func reconcileAgent(t *testing.T, r *AgentReconciler, agent *kubemootv1alpha1.Agent) {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(agent)}); err != nil {
		t.Fatal(err)
	}
}

func TestDeletedAgentWithTheRetiredFinalizerGoesAway(t *testing.T) {
	agent := finalizedAgent(true, agentFinalizerRetired)
	r, _, cli := memoryTypeEnv(t, agent)
	reconcileAgent(t, r, agent)
	err := cli.Get(context.Background(), client.ObjectKeyFromObject(agent), &kubemootv1alpha1.Agent{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("want the Agent gone, got err=%v", err)
	}
}

func TestDeletedAgentHeldByAnotherFinalizerGetsNoWorkload(t *testing.T) {
	agent := finalizedAgent(true, agentFinalizerRetired, otherFinalizer)
	r, _, cli := memoryTypeEnv(t, agent)
	reconcileAgent(t, r, agent)
	got := &kubemootv1alpha1.Agent{}
	if err := cli.Get(context.Background(), client.ObjectKeyFromObject(agent), got); err != nil {
		t.Fatal(err)
	}
	if len(got.Finalizers) != 1 || got.Finalizers[0] != otherFinalizer {
		t.Errorf("finalizers = %v, want only %s", got.Finalizers, otherFinalizer)
	}
	deployments := &appsv1.DeploymentList{}
	if err := cli.List(context.Background(), deployments); err != nil {
		t.Fatal(err)
	}
	if len(deployments.Items) != 0 {
		t.Errorf("a deleted Agent got %d Deployments, want none", len(deployments.Items))
	}
}

func TestLiveAgentIsNotTreatedAsDeleted(t *testing.T) {
	agent := finalizedAgent(false, agentFinalizerRetired)
	r, _, _ := memoryTypeEnv(t, agent)
	deleted, err := r.reconcileDeletedAgent(context.Background(), agent)
	if err != nil || deleted {
		t.Fatalf("deleted=%v err=%v, want neither", deleted, err)
	}
	if len(agent.Finalizers) != 1 {
		t.Errorf("finalizers = %v, want them untouched", agent.Finalizers)
	}
}
