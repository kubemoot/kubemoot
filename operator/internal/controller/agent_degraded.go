/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// ConditionModelDegraded is the Agent condition that says the agent runs on a model that
	// lacks a capability its crew's scheduling rule requires. It is information, not a
	// failure: the agent stays Running and its crew keeps its capacity. It is absent while
	// every requirement is met.
	ConditionModelDegraded = "ModelDegraded"

	reasonUnmetCapability = "UnmetCapability"
)

// degradedPlacement is what a degraded pick lacks and runs on.
type degradedPlacement struct {
	missing []string
	models  []string
}

// degradedOf is the capabilities the picks lack, with the models they run on; nil when
// every requirement is met.
func degradedOf(mulling, triage *modelPick) *degradedPlacement {
	set := map[string]bool{}
	var models []string
	for _, p := range []*modelPick{mulling, triage} {
		if p == nil || len(p.Unmet) == 0 {
			continue
		}
		for _, c := range p.Unmet {
			set[c] = true
		}
		if !slices.Contains(models, p.ModelID) {
			models = append(models, p.ModelID)
		}
	}
	if len(set) == 0 {
		return nil
	}
	missing := make([]string, 0, len(set))
	for c := range set {
		missing = append(missing, c)
	}
	sort.Strings(missing)
	return &degradedPlacement{missing: missing, models: models}
}

// message is the condition message: the missing capabilities and the model used.
func (d *degradedPlacement) message() string {
	return fmt.Sprintf("No available model has %s. The agent runs on %s, so its quality may be lower and it may take longer.",
		strings.Join(describeUnmet(d.missing), ", "), strings.Join(d.models, " and "))
}

// syncModelDegraded sets the ModelDegraded condition from the picks, and clears it when
// the picks meet every requirement.
func syncModelDegraded(agent *kubemootv1alpha1.Agent, mulling, triage *modelPick) {
	d := degradedOf(mulling, triage)
	if d == nil {
		meta.RemoveStatusCondition(&agent.Status.Conditions, ConditionModelDegraded)
		agent.Status.Degraded = nil
		return
	}
	agent.Status.Degraded = &kubemootv1alpha1.DegradedPlacement{Capabilities: d.missing, Models: d.models}
	meta.SetStatusCondition(&agent.Status.Conditions, metav1.Condition{
		Type:               ConditionModelDegraded,
		Status:             metav1.ConditionTrue,
		Reason:             reasonUnmetCapability,
		Message:            d.message(),
		ObservedGeneration: agent.Generation,
	})
}
