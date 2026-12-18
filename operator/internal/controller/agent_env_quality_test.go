package controller

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func qualityPolicyCR(name string, q *kubemootv1alpha1.QualityEvidence) *kubemootv1alpha1.CrewSchedulingPolicy {
	p := placementPolicyCR(name, "")
	p.Spec.QualityEvidence = q
	return p
}

func qualityEnv(t *testing.T, objs ...client.Object) map[string]string {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objs, crewNamingPolicy(testPlacementNS, testPlacementCrew, "p"))...).Build(), Scheme: scheme}
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{
		Name: "a", Namespace: testPlacementNS, Labels: map[string]string{labelCrew: testPlacementCrew},
	}}
	out := map[string]string{}
	for _, e := range r.qualityEvidenceEnvVars(context.Background(), agent) {
		out[e.Name] = e.Value
	}
	return out
}

func TestQualityEvidenceEnv_PolicySettingsReachTheRuntime(t *testing.T) {
	env := qualityEnv(t, qualityPolicyCR("p",
		&kubemootv1alpha1.QualityEvidence{MinResults: ptr.To(int32(25)), ExploreRate: "0.25"}))
	if env[envModelQualityMinResults] != "25" || env[envModelQualityExploreRate] != "0.25" {
		t.Errorf("env = %v", env)
	}
}

func TestQualityEvidenceEnv_UnsetOrInvalidLeavesTheRuntimeDefaults(t *testing.T) {
	if env := qualityEnv(t, qualityPolicyCR("p", nil)); len(env) != 0 {
		t.Errorf("no qualityEvidence must add no env, got %v", env)
	}
	if env := qualityEnv(t); len(env) != 0 {
		t.Errorf("no policy must add no env, got %v", env)
	}
	env := qualityEnv(t, qualityPolicyCR("p",
		&kubemootv1alpha1.QualityEvidence{MinResults: ptr.To(int32(0)), ExploreRate: "lots"}))
	if len(env) != 0 {
		t.Errorf("invalid values must be left out, got %v", env)
	}
	if env := qualityEnv(t, qualityPolicyCR("p", &kubemootv1alpha1.QualityEvidence{ExploreRate: "0"})); env[envModelQualityExploreRate] != "0" {
		t.Errorf("an explicit 0 turns exploration off, got %v", env)
	}
}

func TestQualityEvidenceEnv_OtherCrewsPolicyIsIgnored(t *testing.T) {
	env := qualityEnv(t, qualityPolicyCR("not-named", &kubemootv1alpha1.QualityEvidence{ExploreRate: "0.5"}))
	if len(env) != 0 {
		t.Errorf("a policy for another crew must not apply, got %v", env)
	}
}
