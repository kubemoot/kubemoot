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
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// ConditionTemplate is the Agent condition a template reports: True while the Agent is dormant.
	ConditionTemplate = "Template"
	// reasonDormantTemplate is the reason of the Template condition.
	reasonDormantTemplate = "Dormant"
)

// isTemplate reports whether the Agent is a dormant template. Safe on nil.
func isTemplate(a *kubemootv1alpha1.Agent) bool { return a != nil && a.Spec.Template }

// liveAgents lists the Agents that run, in the namespace and under the options given: templates are left out.
// Every list that decides running work (accounts, rosters, hints) reads agents through this, so a dormant
// template is never counted as an agent that runs.
func liveAgents(ctx context.Context, c client.Reader, opts ...client.ListOption) ([]kubemootv1alpha1.Agent, error) {
	list := &kubemootv1alpha1.AgentList{}
	if err := c.List(ctx, list, opts...); err != nil {
		return nil, err
	}
	return kubemootv1alpha1.LiveAgents(list.Items), nil
}

// reconcileTemplate is all the controller does for a template Agent: it records that the Agent is
// dormant. A template gets no Deployment, Service, ConfigMap or pod and publishes no resume: the
// Agent exists to be copied by a formation, never to run.
func (r *AgentReconciler) reconcileTemplate(ctx context.Context, agent *kubemootv1alpha1.Agent) error {
	cond := metav1.Condition{
		Type: ConditionTemplate, Status: metav1.ConditionTrue, Reason: reasonDormantTemplate,
		Message:            fmt.Sprintf("Agent %s is a template: it runs nothing and a crew is formed from a copy of it", agent.Name),
		ObservedGeneration: agent.Generation,
	}
	if !meta.SetStatusCondition(&agent.Status.Conditions, cond) {
		return nil
	}
	if err := r.Status().Update(ctx, agent); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("recording the Template condition: %w", err)
	}
	return nil
}
