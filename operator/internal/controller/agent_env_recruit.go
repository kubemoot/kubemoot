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

	corev1 "k8s.io/api/core/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	envRecruitWhen             = "KUBEMOOT_DISCUSS_RECRUIT_WHEN"
	envRecruitScope            = "KUBEMOOT_DISCUSS_RECRUIT_SCOPE"
	envRecruitSignal           = "KUBEMOOT_DISCUSS_RECRUIT_SIGNAL"
	envRecruitMaxPerDiscussion = "KUBEMOOT_DISCUSS_RECRUIT_MAX_PER_DISCUSSION"
)

// coordinatorRecruitEnvVars tells the coordinator when and how it may ask for help, as its crew's consensus
// archetype declares. Nothing is set when the archetype is missing or declares no recruit block, and the runtime
// then never asks: absent means never. Only a coordinator gets these, so a seated recruit cannot itself ask.
func (r *AgentReconciler) coordinatorRecruitEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	archetype := r.crewArchetype(ctx, agent)
	if archetype == nil {
		return nil
	}
	return recruitEnvVars(archetype.Spec.Recruit)
}

// recruitEnvVars is the coordinator environment for an archetype's recruit block.
func recruitEnvVars(recruit *kubemootv1alpha1.ArchetypeRecruit) []corev1.EnvVar {
	if recruit == nil {
		return nil
	}
	var env []corev1.EnvVar
	if recruit.When != "" {
		env = append(env, corev1.EnvVar{Name: envRecruitWhen, Value: string(recruit.When)})
	}
	if recruit.Scope != "" {
		env = append(env, corev1.EnvVar{Name: envRecruitScope, Value: string(recruit.Scope)})
	}
	if recruit.Signal != "" {
		env = append(env, corev1.EnvVar{Name: envRecruitSignal, Value: recruit.Signal})
	}
	if recruit.MaxPerDiscussion != nil {
		env = append(env, corev1.EnvVar{Name: envRecruitMaxPerDiscussion, Value: strconv.Itoa(int(*recruit.MaxPerDiscussion))})
	}
	return env
}
