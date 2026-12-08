/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// fitness_setup_wait.go reads the state a WAIT of a scenario's setup stands on: a status condition of a
// named object, or of every object a label selector matches, in the trial's sandbox namespace. The wait
// ends when the state is seen; the timeout is only the safety net for a state that never comes.
package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

// waitObservation is what one look at a WAIT's objects found.
type waitObservation struct {
	// Found is how many objects the target names or the selector matches.
	Found int
	// Met is how many of them show the condition.
	Met int
	// Seen describes what the objects show now, for the message of a wait that has not ended.
	Seen string
}

// satisfied is true when the target exists and every object it names shows the condition. A selector
// that matches nothing is not satisfied: the state a wait stands on is not there yet.
func (o waitObservation) satisfied() bool { return o.Found > 0 && o.Met == o.Found }

// observeWait looks once at the objects of a WAIT. A missing object is an observation (Found 0), not an
// error: a Deployment's pods appear some moments after the Deployment.
func observeWait(ctx context.Context, c client.Client, sandbox string, w fitnessscript.SetupWait) (waitObservation, error) {
	objs, err := waitTargets(ctx, c, sandbox, w)
	if err != nil {
		return waitObservation{}, err
	}
	obs := waitObservation{Found: len(objs)}
	seen := make([]string, 0, len(objs))
	for i := range objs {
		status, reason := fixtureCondition(&objs[i], w.ConditionType)
		if status == w.ConditionStatus {
			obs.Met++
		}
		seen = append(seen, fmt.Sprintf("%s/%s %s", objs[i].GetKind(), objs[i].GetName(), describeCondition(w.ConditionType, status, reason)))
	}
	obs.Seen = strings.Join(seen, "; ")
	if obs.Found == 0 {
		obs.Seen = "no " + w.Kind + " found"
	}
	return obs, nil
}

// waitTargets fetches the object a WAIT names, or every object its selector matches, in the sandbox.
func waitTargets(ctx context.Context, c client.Client, sandbox string, w fitnessscript.SetupWait) ([]unstructured.Unstructured, error) {
	if w.Selector == "" {
		obj := &unstructured.Unstructured{}
		obj.SetAPIVersion(w.APIVersion)
		obj.SetKind(w.Kind)
		err := c.Get(ctx, types.NamespacedName{Namespace: sandbox, Name: w.Name}, obj)
		if errors.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return []unstructured.Unstructured{*obj}, nil
	}
	sel, err := labels.Parse(w.Selector)
	if err != nil {
		return nil, fmt.Errorf("%w: selector %q: %v", errFixtureRefused, w.Selector, err)
	}
	list := &unstructured.UnstructuredList{}
	list.SetAPIVersion(w.APIVersion)
	list.SetKind(w.Kind + "List")
	if err := c.List(ctx, list, client.InNamespace(sandbox), client.MatchingLabelsSelector{Selector: sel}); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// fixtureCondition reads a status condition of an object: its status and reason, "" for both when the object
// shows no such condition.
func fixtureCondition(obj *unstructured.Unstructured, condType string) (status, reason string) {
	conds, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conds {
		m, ok := c.(map[string]any)
		if !ok || m["type"] != condType {
			continue
		}
		status, _ = m["status"].(string)
		reason, _ = m["reason"].(string)
		return status, reason
	}
	return "", ""
}

func describeCondition(condType, status, reason string) string {
	switch {
	case status == "":
		return "shows no " + condType + " condition"
	case reason == "":
		return condType + "=" + status
	}
	return fmt.Sprintf("%s=%s (%s)", condType, status, reason)
}

// waitTimedOut is the safety net: true when the wait was first looked at a timeout ago or longer.
func waitTimedOut(since *time.Time, now time.Time, timeout time.Duration) bool {
	return since != nil && now.Sub(*since) >= timeout
}
