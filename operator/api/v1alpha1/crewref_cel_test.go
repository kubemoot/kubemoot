/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/yaml"
)

// celErrors runs the CEL rules of a CRD's spec against one spec object, as the API server does.
func celErrors(t *testing.T, crdFile string, spec map[string]any) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", crdFile))
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(data, &crd); err != nil {
		t.Fatal(err)
	}
	v1Spec := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	var internal apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(&v1Spec, &internal, nil); err != nil {
		t.Fatal(err)
	}
	structural, err := structuralschema.NewStructural(&internal)
	if err != nil {
		t.Fatal(err)
	}
	errs, _ := celschema.NewValidator(structural, false, 1000000).
		Validate(context.Background(), field.NewPath("spec"), structural, spec, nil, 1000000000)
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Detail)
	}
	return out
}

func mustFail(t *testing.T, got []string, message string) {
	t.Helper()
	if len(got) != 1 || !strings.Contains(got[0], message) {
		t.Errorf("errors = %v, want one saying %q", got, message)
	}
}

func mustPass(t *testing.T, got []string) {
	t.Helper()
	if len(got) != 0 {
		t.Errorf("errors = %v, want none", got)
	}
}

const policyCRD = "kubemoot.ai_mcpqualitypolicies.yaml"
const catalogCRD = "kubemoot.ai_mcpcatalogs.yaml"

func TestConsideringNeedsACrewOnlyWhileEnabled(t *testing.T) {
	crew := map[string]any{"name": "pilot"}
	mustFail(t, celErrors(t, policyCRD, map[string]any{"considering": map[string]any{"enabled": true}}), "crewRef is required while enabled is true")
	mustPass(t, celErrors(t, policyCRD, map[string]any{"considering": map[string]any{"enabled": false}}))
	mustPass(t, celErrors(t, policyCRD, map[string]any{"considering": map[string]any{"enabled": true, "crewRef": crew}}))
	mustPass(t, celErrors(t, policyCRD, map[string]any{"considering": map[string]any{"enabled": true, "crewRef": map[string]any{"name": "pilot", "namespace": "crews"}}}))
	mustPass(t, celErrors(t, policyCRD, map[string]any{}))
}

func TestAgentCatalogNeedsACrew(t *testing.T) {
	url := "https://example.org/catalog"
	mustFail(t, celErrors(t, catalogCRD, map[string]any{"type": "agent", "url": url}), "crewRef is required for type agent")
	mustPass(t, celErrors(t, catalogCRD, map[string]any{"type": "agent", "url": url, "crewRef": map[string]any{"name": "pilot"}}))
	mustPass(t, celErrors(t, catalogCRD, map[string]any{"type": "official-registry", "url": url}))
}

func TestCRDsCarryNoAgentRefAnyMore(t *testing.T) {
	for _, f := range []string{policyCRD, catalogCRD} {
		data, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "agentRef") {
			t.Errorf("%s still names an agentRef: work is asked of a crew", f)
		}
	}
}

func TestAskedCrewRefResolvesItsNamespace(t *testing.T) {
	if got := (AskedCrewRef{Name: "a"}).ResolvedNamespace("owner"); got != "owner" {
		t.Errorf("namespace = %q, want the owner's", got)
	}
	if got := (AskedCrewRef{Name: "a", Namespace: "x"}).ResolvedNamespace("owner"); got != "x" {
		t.Errorf("namespace = %q, want x", got)
	}
}

func TestDiscoveryNeedsACrewOnlyWhileEnabled(t *testing.T) {
	const gatewayCRD = "kubemoot.ai_mcpgateways.yaml"
	spec := func(discovery map[string]any) map[string]any {
		return map[string]any{"metaTools": map[string]any{"enabled": true, "discovery": discovery}}
	}
	mustFail(t, celErrors(t, gatewayCRD, spec(map[string]any{"enabled": true})), "crewRef is required while enabled is true")
	mustPass(t, celErrors(t, gatewayCRD, spec(map[string]any{"enabled": false})))
	mustPass(t, celErrors(t, gatewayCRD, spec(map[string]any{"enabled": true, "crewRef": map[string]any{"name": "scout"}})))
}

func TestGatewayCRDNamesNoAgentAddress(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", "kubemoot.ai_mcpgateways.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "agentEndpoint") {
		t.Error("the gateway CRD still holds an agentEndpoint: discovery is asked of a crew")
	}
}
