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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func memoryAgent(crew string) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: poolNS, Labels: map[string]string{labelCrew: crew}}}
}

func TestACrewOnlySubcrewsAgentsAreToldNotToReadTheMootsMemory(t *testing.T) {
	marked := poolCrew("scribe-1", "", false)
	marked.Annotations = map[string]string{annoMemoryScope: "crew-only"}
	plain := poolCrew("scribe-2", "", false)
	r := &AgentReconciler{Client: mootFakeClient(t, marked, plain)}
	ctx := context.Background()
	if env := r.crewOnlyMemoryEnv(ctx, memoryAgent("scribe-1")); len(env) != 1 || env[0].Name != envMemoryMootRead || env[0].Value != "false" {
		t.Errorf("env %v, want the Moot read off", env)
	}
	for name, a := range map[string]*kubemootv1alpha1.Agent{"an unmarked crew": memoryAgent("scribe-2"),
		"a crew that is gone": memoryAgent("gone"), "no crew label": memoryAgent("")} {
		if env := r.crewOnlyMemoryEnv(ctx, a); len(env) != 0 {
			t.Errorf("%s: env %v, want none", name, env)
		}
	}
}
