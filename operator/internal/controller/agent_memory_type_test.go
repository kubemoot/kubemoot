package controller

import (
	"context"
	"strings"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func memoryTypeAgent(m *kubemootv1alpha1.MemoryConfig) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "ns"},
		Spec:       kubemootv1alpha1.AgentSpec{Memory: m},
	}
}

func memoryTypeEnv(t *testing.T, agent *kubemootv1alpha1.Agent) (*AgentReconciler, *events.FakeRecorder, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(agent).Build()
	rec := events.NewFakeRecorder(5)
	return &AgentReconciler{Client: cli, Recorder: rec}, rec, cli
}

func TestRetireRemovedMemoryTypeMapsRedisToTheDefaultAndWarns(t *testing.T) {
	agent := memoryTypeAgent(&kubemootv1alpha1.MemoryConfig{Type: memoryTypeRemoved, Endpoint: "redis://x", MaxMessages: 7})
	r, rec, cli := memoryTypeEnv(t, agent)
	changed, err := r.retireRemovedMemoryType(context.Background(), agent)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	got := &kubemootv1alpha1.Agent{}
	if err := cli.Get(context.Background(), client.ObjectKeyFromObject(agent), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Memory.Type != memoryTypeDefault || got.Spec.Memory.MaxMessages != 7 {
		t.Errorf("the type moves to the default and the rest stays: %+v", got.Spec.Memory)
	}
	select {
	case e := <-rec.Events:
		if !strings.Contains(e, "Warning") || !strings.Contains(e, reasonMemoryTypeRemoved) || !strings.Contains(e, "redis") {
			t.Errorf("the event names the change: %s", e)
		}
	default:
		t.Error("a Warning event names the change")
	}
}

func TestRetireRemovedMemoryTypeLeavesOtherAgentsAlone(t *testing.T) {
	for _, typ := range []string{memoryTypeDefault, ""} {
		t.Run("type "+typ, func(t *testing.T) {
			agent := memoryTypeAgent(&kubemootv1alpha1.MemoryConfig{Type: typ})
			r, rec, _ := memoryTypeEnv(t, agent)
			changed, err := r.retireRemovedMemoryType(context.Background(), agent)
			if err != nil || changed {
				t.Errorf("changed=%v err=%v", changed, err)
			}
			if len(rec.Events) != 0 {
				t.Errorf("no event: %v", <-rec.Events)
			}
		})
	}
}

func TestRetireRemovedMemoryTypeWithNoMemoryBlockDoesNothing(t *testing.T) {
	agent := memoryTypeAgent(nil)
	r, _, _ := memoryTypeEnv(t, agent)
	if changed, err := r.retireRemovedMemoryType(context.Background(), agent); err != nil || changed {
		t.Errorf("changed=%v err=%v", changed, err)
	}
}

func TestRetireRemovedMemoryTypeWithoutARecorderStillMaps(t *testing.T) {
	agent := memoryTypeAgent(&kubemootv1alpha1.MemoryConfig{Type: memoryTypeRemoved})
	r, _, _ := memoryTypeEnv(t, agent)
	r.Recorder = nil
	if changed, err := r.retireRemovedMemoryType(context.Background(), agent); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if agent.Spec.Memory.Type != memoryTypeDefault {
		t.Errorf("type: %s", agent.Spec.Memory.Type)
	}
}

func TestRetireRemovedMemoryTypeOfAnAgentThatIsGoneIsNotAnError(t *testing.T) {
	agent := memoryTypeAgent(&kubemootv1alpha1.MemoryConfig{Type: memoryTypeRemoved})
	r, _, cli := memoryTypeEnv(t, agent)
	if err := cli.Delete(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.retireRemovedMemoryType(context.Background(), agent); err != nil || changed {
		t.Errorf("changed=%v err=%v", changed, err)
	}
}
