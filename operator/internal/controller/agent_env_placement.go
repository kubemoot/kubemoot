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
	"strconv"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

// envSchedulerPlacementPolicy tells the agent runtime which placement policy
// decides where its model calls run.
const envSchedulerPlacementPolicy = "KUBEMOOT_SCHEDULER_PLACEMENT_POLICY"

// envPlacementServiceURL tells the agent runtime to call the placement service
// at this URL. It is absent only before the realm's KubemootConfig has been read.
const envPlacementServiceURL = "KUBEMOOT_PLACEMENT_SERVICE_URL"

// defaultPlacementPolicy applies when neither the crew nor the realm sets one.
const defaultPlacementPolicy = "learned"

// resolvePlacementPolicy picks the crew's placement policy, else the realm's,
// else the default.
func resolvePlacementPolicy(crewPolicy *kubemootv1alpha1.CrewSchedulingPolicy, realm string) string {
	if crewPolicy != nil && crewPolicy.Spec.PlacementPolicy != "" {
		return crewPolicy.Spec.PlacementPolicy
	}
	if realm != "" {
		return realm
	}
	return defaultPlacementPolicy
}

// placementPolicyEnvVar returns the agent's resolved placement policy env var.
func (r *AgentReconciler) placementPolicyEnvVar(ctx context.Context, agent *kubemootv1alpha1.Agent) corev1.EnvVar {
	realm := ""
	if r.ConfigCache != nil {
		realm = r.ConfigCache.GetPlacementPolicy()
	}
	return corev1.EnvVar{
		Name:  envSchedulerPlacementPolicy,
		Value: resolvePlacementPolicy(r.agentPolicy(ctx, agent), realm),
	}
}

// placementServiceEnvVars returns the placement service URL env var when the
// realm enables the service with a URL, and nothing otherwise.
func (r *AgentReconciler) placementServiceEnvVars() []corev1.EnvVar {
	if r.ConfigCache == nil {
		return nil
	}
	url := r.ConfigCache.GetPlacementServiceURL()
	if url == "" {
		return nil
	}
	return []corev1.EnvVar{{Name: envPlacementServiceURL, Value: url}}
}

// Env vars carrying the policy's qualityEvidence settings to the agent runtime. Each is
// set only when the policy sets it; the runtime's defaults are 10 results and 0.05.
const (
	envModelQualityMinResults  = "KUBEMOOT_MODEL_QUALITY_MIN_RESULTS"
	envModelQualityExploreRate = "KUBEMOOT_MODEL_QUALITY_EXPLORE_RATE"
)

// qualityEvidenceEnvVars returns the agent's measured-quality settings from the policy
// that governs its crew when it sets spec.qualityEvidence. A min-results of 0 or less
// and an explore rate that does not parse in [0.0, 1.0] are left out, so the runtime keeps
// its defaults for them.
func (r *AgentReconciler) qualityEvidenceEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	if p := r.agentPolicy(ctx, agent); p != nil && p.Spec.QualityEvidence != nil {
		return qualityEvidenceEnv(p.Spec.QualityEvidence)
	}
	return nil
}

// qualityEvidenceEnv renders the settings that are set and valid.
func qualityEvidenceEnv(q *kubemootv1alpha1.QualityEvidence) []corev1.EnvVar {
	var env []corev1.EnvVar
	if q.MinResults != nil && *q.MinResults > 0 {
		env = append(env, corev1.EnvVar{Name: envModelQualityMinResults, Value: strconv.Itoa(int(*q.MinResults))})
	}
	if rate, ok := parseQualityBias(q.ExploreRate); ok {
		env = append(env, corev1.EnvVar{Name: envModelQualityExploreRate, Value: strconv.FormatFloat(rate, 'f', -1, 64)})
	}
	return env
}
