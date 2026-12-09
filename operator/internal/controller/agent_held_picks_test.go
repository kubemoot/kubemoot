package controller

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The engine type of the bound server reaches the agent, so its fallback model speaks to that engine.
const heldTestEndpoint = "http://held.test"

func TestBaseAgentEnvVarsCarryTheServersEngineType(t *testing.T) {
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a"}}
	server := &kubemootv1alpha1.ModelServer{Spec: kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeVLLM}}
	pick := &modelPick{ModelID: "m", Endpoint: heldTestEndpoint, Server: server}

	got, ok := envValue(baseAgentEnvVars(agent, "", pick, pick, 8080), envModelServer)
	if !ok || got != string(kubemootv1alpha1.ServerTypeVLLM) {
		t.Errorf("%s = %q (set %v), want vllm", envModelServer, got, ok)
	}
	if _, ok := envValue(baseAgentEnvVars(agent, "", &modelPick{ModelID: "m"}, nil, 8080), envModelServer); ok {
		t.Errorf("%s set for a pick with no known server", envModelServer)
	}
	if _, ok := envValue(baseAgentEnvVars(agent, "", nil, nil, 8080), envModelServer); ok {
		t.Errorf("%s set with no pick", envModelServer)
	}
}

// A held pick keeps the engine type the Deployment was built with, so a missing model rolls nothing.
func TestHeldPickKeepsTheEngineType(t *testing.T) {
	dep := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		Containers: []corev1.Container{{Env: []corev1.EnvVar{
			{Name: envModelModel, Value: "m"}, {Name: envModelEndpoint, Value: heldTestEndpoint},
			{Name: envModelServer, Value: string(kubemootv1alpha1.ServerTypeOllama)}}}}}}}}
	mulling, _ := picksFromDeployment(dep)
	if mulling == nil || mulling.engineType() != string(kubemootv1alpha1.ServerTypeOllama) {
		t.Errorf("held pick = %+v, want engine type ollama", mulling)
	}
}
