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
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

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
	for _, word := range []string{"gather", "calculate", "fact-check", "answer", "triage"} {
		if got := workEnv(word)[workEnvName]; got != word {
			t.Errorf("work %q: env = %q", word, got)
		}
	}
	// The old word for fact-check is accepted for one release and reaches the runtime
	// as fact-check, so no runtime has to know it.
	if got := workEnv("review")[workEnvName]; got != "fact-check" {
		t.Errorf("work review: env = %q, want fact-check", got)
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

	DescribeTable("accepts each of the five words and the old word for fact-check",
		func(word string) {
			u := agent("work-ok-"+word, word)
			Expect(k8sClient.Create(ctx, u)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
		},
		Entry("gather", "gather"), Entry("calculate", "calculate"), Entry("fact-check", "fact-check"),
		Entry("the old word", "review"), Entry("answer", "answer"), Entry("triage", "triage"),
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

// The five words are declared in the Agent CRD, the bus schemas and the runtime's
// AgentWork.WORDS (which its own test checks against the same schema files); this keeps
// the CRD's enum equal to the schema's, so the three cannot drift apart.
func TestWorkEnumMatchesTheBusSchema(t *testing.T) {
	crdBytes, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", "kubemoot.ai_agents.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var crd struct {
		Spec struct {
			Versions []struct {
				Schema struct {
					OpenAPIV3Schema struct {
						Properties struct {
							Spec struct {
								Properties map[string]struct {
									Enum []string `json:"enum"`
								} `json:"properties"`
							} `json:"spec"`
						} `json:"properties"`
					} `json:"openAPIV3Schema"`
				} `json:"schema"`
			} `json:"versions"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(crdBytes, &crd); err != nil {
		t.Fatal(err)
	}
	fromCRD := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties.Spec.Properties["work"].Enum

	schemaBytes, err := os.ReadFile(filepath.Join("..", "..", "pkg", "bus", "schema", "work.json"))
	if err != nil {
		t.Fatal(err)
	}
	var call struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(schemaBytes, &call); err != nil {
		t.Fatal(err)
	}
	// Five words an agent declares, and the old word for fact-check kept for one release.
	if len(fromCRD) != 6 || fromCRD[5] != "review" || !reflect.DeepEqual(fromCRD, call.Enum) {
		t.Fatalf("CRD enum %v, bus schema enum %v", fromCRD, call.Enum)
	}
}
