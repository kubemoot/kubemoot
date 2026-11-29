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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	workEnvName   = "KUBEMOOT_WORK"
	workAgentKind = "Agent"
)

func workEnv(work string) map[string]string {
	agent := &kubemootv1alpha1.Agent{Spec: kubemootv1alpha1.AgentSpec{Work: work}}
	out := map[string]string{}
	for _, e := range agentDiscussRelevanceEnvVars(agent) {
		out[e.Name] = e.Value
	}
	return out
}

// A declared work word reaches the runtime as KUBEMOOT_WORK; with none declared
// the variable is absent, so the runtime derives the word from the discuss role.
func TestWorkEnv(t *testing.T) {
	for _, word := range []string{"gather", "calculate", "review", "answer", "triage"} {
		if got := workEnv(word)[workEnvName]; got != word {
			t.Errorf("work %q: env = %q", word, got)
		}
	}
	if v, set := workEnv("")[workEnvName]; set {
		t.Errorf("no work declared must set no env, got %q", v)
	}
}

// These specs run against the real CRD in envtest: the schema is where an
// unknown work word is refused at admission.
var _ = Describe("Agent spec.work", func() {
	gvk := schema.GroupVersionKind{Group: tierCRDGroup, Version: kubemootv1alpha1.GroupVersion.Version, Kind: workAgentKind}
	ctx := context.Background()

	agent := func(name string, work any) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{tierCRDSpec: map[string]any{"work": work}}}
		u.SetGroupVersionKind(gvk)
		u.SetName(name)
		u.SetNamespace("default")
		return u
	}

	DescribeTable("accepts each of the five words",
		func(word string) {
			u := agent("work-ok-"+word, word)
			Expect(k8sClient.Create(ctx, u)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
		},
		Entry("gather", "gather"), Entry("calculate", "calculate"), Entry("review", "review"),
		Entry("answer", "answer"), Entry("triage", "triage"),
	)

	DescribeTable("refuses",
		func(word string) {
			err := k8sClient.Create(ctx, agent("work-bad", word))
			Expect(err).To(HaveOccurred())
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), err.Error())
			Expect(err.Error()).To(ContainSubstring("Unsupported value"))
			Expect(err.Error()).To(ContainSubstring("gather"))
		},
		Entry("an unknown word", "summarize"),
		Entry("a model-like word", "qwen"),
		Entry("a wrong case", "Review"),
	)
})
