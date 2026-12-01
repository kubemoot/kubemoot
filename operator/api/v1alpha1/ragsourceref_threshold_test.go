/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	"regexp"
	"slices"
	"testing"
)

// A RAGSource binding's threshold is optional with no default: unset means no relevance
// floor. A value is accepted from 0 to 1 and anything else is refused by the CRD schema.
func TestAgentRAGSourceThresholdSchema(t *testing.T) {
	for _, dir := range publishedCRDDirs() {
		crd := loadCRD(t, append(dir, "kubemoot.ai_agents.yaml")...)
		spec := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
		item := spec.Properties["ragSources"].Items.Schema
		threshold, ok := item.Properties["threshold"]
		if !ok {
			t.Fatalf("%v: spec.ragSources[].threshold is missing", dir)
		}
		if threshold.Default != nil {
			t.Errorf("%v: threshold must have no default, got %s", dir, threshold.Default.Raw)
		}
		if slices.Contains(item.Required, "threshold") {
			t.Errorf("%v: threshold must stay optional", dir)
		}
		checkThresholdPattern(t, dir, threshold.Pattern)
	}
}

// checkThresholdPattern: the pattern accepts every value from 0 to 1 the docs show and
// refuses anything outside that range or not written as a plain decimal.
func checkThresholdPattern(t *testing.T, dir []string, pattern string) {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for _, good := range []string{"", "0", "0.35", "0.0", "1", "1.0", "0.999"} {
		if !re.MatchString(good) {
			t.Errorf("%v: %q should be accepted", dir, good)
		}
	}
	for _, bad := range []string{"1.01", "-0.1", ".5", "0.", "abc", "1e-1", "2", "10", " 0.5", "0,5"} {
		if re.MatchString(bad) {
			t.Errorf("%v: %q should be refused", dir, bad)
		}
	}
}
