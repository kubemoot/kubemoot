/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// toolEntryPattern reads the pattern the Agent CRD puts on each enabledTools or disabledTools entry.
func toolEntryPattern(t *testing.T, field string) *regexp.Regexp {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", "kubemoot.ai_agents.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	spec := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	items := spec.Properties[field].Items
	if items == nil || items.Schema == nil || items.Schema.Pattern == "" {
		t.Fatalf("spec.%s entries carry no pattern", field)
	}
	return regexp.MustCompile(items.Schema.Pattern)
}

func TestAgentToolEntriesAreANameOrAServerAndAName(t *testing.T) {
	for _, field := range []string{"enabledTools", "disabledTools"} {
		re := toolEntryPattern(t, field)
		for _, ok := range []string{"search", "workspace_head", "oreilly-person-mcp/search_oreilly_content", "k8s.pods_list"} {
			if !re.MatchString(ok) {
				t.Errorf("%s: %q is refused, want accepted", field, ok)
			}
		}
		for _, bad := range []string{"", "a/b/c", "/search", "server/", "two words", "server/two words"} {
			if re.MatchString(bad) {
				t.Errorf("%s: %q is accepted, want refused", field, bad)
			}
		}
	}
}
