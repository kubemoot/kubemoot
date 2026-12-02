/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// memOverride is one applyMemoryOverrides outcome: the values after the override is applied to the
// defaults. Table cases compare against it.
type memOverride struct {
	enabled bool
	injt    int32
}

var memDefaults = memOverride{enabled: true, injt: 8}

func runMemOverride(start memOverride, cfg *kubemootv1alpha1.CrewMemoryConfig) memOverride {
	got := start
	applyMemoryOverrides(cfg, &got.enabled, &got.injt)
	return got
}

// TestApplyMemoryOverrides pins the override contract: a nil config leaves the defaults untouched, the
// *bool honors an explicit false, and the int overrides only when positive. How many facts are kept
// and for how long (maxFacts, ttlDays, verifyOnAdd) is the Moot store's setting, not an override.
func TestApplyMemoryOverrides(t *testing.T) {
	bptr := func(b bool) *bool { return &b }
	cases := []struct {
		name  string
		start memOverride
		cfg   *kubemootv1alpha1.CrewMemoryConfig
		want  memOverride
	}{
		{"nil config leaves defaults", memDefaults, nil, memDefaults},
		{"explicit false honored, zero limit ignored", memDefaults,
			&kubemootv1alpha1.CrewMemoryConfig{Enabled: bptr(false)}, memOverride{enabled: false, injt: 8}},
		{"positive limit overrides, nil bool untouched", memDefaults,
			&kubemootv1alpha1.CrewMemoryConfig{InjectLimit: 3}, memOverride{enabled: true, injt: 3}},
		{"explicit true on enabled", memOverride{enabled: false, injt: 8},
			&kubemootv1alpha1.CrewMemoryConfig{Enabled: bptr(true)}, memDefaults},
		{"the settings the store owns change nothing", memDefaults,
			&kubemootv1alpha1.CrewMemoryConfig{MaxFacts: 100, TTLDays: 30, VerifyOnAdd: bptr(false)}, memDefaults},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := runMemOverride(tc.start, tc.cfg); got != tc.want {
				t.Errorf("applyMemoryOverrides = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// fakeStore is a Moot store client's address for the wiring tests.
type fakeEndpoint struct{ ns, url string }

func (f fakeEndpoint) Namespace() string { return f.ns }
func (f fakeEndpoint) URL() string       { return f.url }

const (
	otherMootNS = "moot-b"
	storeNS     = "moot-a"
	storeURL    = "http://moot-store.kubemoot.svc:8080"
)

func memoryEnv(t *testing.T, ep StoreEndpoint, namespace string) map[string]string {
	t.Helper()
	scheme := agentReconcileScheme(t)
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).Build(), Scheme: scheme, MemoryStore: ep}
	out := map[string]string{}
	for _, e := range r.memoryEnvVars(context.Background(), namespace) {
		out[e.Name] = e.Value
	}
	return out
}

func TestAnAgentOfTheMootsNamespaceIsToldWhereTheStoreIs(t *testing.T) {
	env := memoryEnv(t, fakeEndpoint{storeNS, storeURL}, storeNS)
	if env["KUBEMOOT_MEMORY_STORE_URL"] != storeURL || env["KUBEMOOT_MEMORY_STORE_TOKEN_FILE"] != mootstore.PodTokenFile {
		t.Errorf("env = %v", env)
	}
	for _, retired := range []string{"KUBEMOOT_MEMORY_MAX_FACTS", "KUBEMOOT_MEMORY_TTL_DAYS", "KUBEMOOT_MEMORY_VERIFY_ON_ADD",
		"KUBEMOOT_MEMORY_PERSON_RETENTION_SECONDS"} {
		if _, ok := env[retired]; ok {
			t.Errorf("%s is the store's setting now, and is still set", retired)
		}
	}
}

func TestAnAgentWithNoStoreForItsNamespaceGetsNoAddress(t *testing.T) {
	for name, ep := range map[string]StoreEndpoint{
		"no store":                nil,
		"a store of another Moot": fakeEndpoint{otherMootNS, storeURL},
	} {
		env := memoryEnv(t, ep, storeNS)
		if _, ok := env["KUBEMOOT_MEMORY_STORE_URL"]; ok {
			t.Errorf("%s: the agent is given a store address: %v", name, env)
		}
		if env["KUBEMOOT_MEMORY_ENABLED"] != valueTrue {
			t.Errorf("%s: env = %v", name, env)
		}
	}
}

func deploymentOf(t *testing.T, ep StoreEndpoint, namespace string) corev1.PodSpec {
	t.Helper()
	scheme := agentReconcileScheme(t)
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).Build(), Scheme: scheme,
		ConfigCache: NewConfigCache(), MemoryStore: ep}
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a1", Namespace: namespace, Labels: map[string]string{labelCrew: testCrewA}}}
	return r.buildDeployment(context.Background(), agent, nil, nil, "cm", "hash").Spec.Template.Spec
}

func tokenVolume(spec corev1.PodSpec) *corev1.Volume {
	for i := range spec.Volumes {
		if spec.Volumes[i].Name == storeTokenVolume {
			return &spec.Volumes[i]
		}
	}
	return nil
}

func TestAnAgentPodGetsTheStoreTokenWithTheStoresAudience(t *testing.T) {
	volume := tokenVolume(deploymentOf(t, fakeEndpoint{storeNS, storeURL}, storeNS))
	if volume == nil || volume.Projected == nil || len(volume.Projected.Sources) != 1 {
		t.Fatalf("no projected token volume: %+v", volume)
	}
	tok := volume.Projected.Sources[0].ServiceAccountToken
	if tok == nil || tok.Audience != mootstore.Audience || tok.Path != storeTokenPath || *tok.ExpirationSeconds != 3600 {
		t.Errorf("token projection = %+v", tok)
	}
}

func TestTheStoreTokenIsMountedReadOnlyWhereTheRuntimeReadsIt(t *testing.T) {
	spec := deploymentOf(t, fakeEndpoint{storeNS, storeURL}, storeNS)
	mounted := false
	for _, m := range spec.Containers[0].VolumeMounts {
		mounted = mounted || (m.Name == storeTokenVolume && m.ReadOnly && m.MountPath+"/"+storeTokenPath == mootstore.PodTokenFile)
	}
	if !mounted {
		t.Errorf("the token is not mounted read-only: %+v", spec.Containers[0].VolumeMounts)
	}
}

func TestAnAgentPodGetsNoStoreTokenWhenTheStoreDoesNotServeItsNamespace(t *testing.T) {
	for name, ep := range map[string]StoreEndpoint{"no endpoint": nil, "another Moot": fakeEndpoint{otherMootNS, storeURL}} {
		if tokenVolume(deploymentOf(t, ep, storeNS)) != nil {
			t.Errorf("%s: the agent pod has the token volume", name)
		}
	}
}

func TestTheMootsDoorGetsTheStoreAddressAndToken(t *testing.T) {
	moot := crewWithIdentity(true, nil)
	moot.Namespace = storeNS
	r := &MootReconciler{ConfigCache: NewConfigCache(), MemoryStore: fakeEndpoint{storeNS, storeURL}}
	spec := r.doors().buildDeployment(mootDoor(moot)).Spec.Template.Spec
	applyMootStore(&spec, mootDoor(moot), r.MemoryStore)
	env := map[string]string{}
	for _, e := range spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	if env[mootstore.EnvURL] != storeURL || env[mootstore.EnvNamespace] != storeNS || env[mootstore.EnvTokenFile] != mootstore.PodTokenFile {
		t.Errorf("env = %v", env)
	}
	found := false
	for _, v := range spec.Volumes {
		found = found || v.Name == storeTokenVolume
	}
	if !found {
		t.Error("the door has no token volume")
	}
	bare := r.doors().buildDeployment(mootDoor(moot)).Spec.Template.Spec
	applyMootStore(&bare, mootDoor(moot), fakeEndpoint{otherMootNS, storeURL})
	applyMootStore(&bare, mootDoor(moot), nil)
	for _, e := range bare.Containers[0].Env {
		if e.Name == mootstore.EnvURL {
			t.Error("a store of another Moot, or none, reached the door")
		}
	}
}
