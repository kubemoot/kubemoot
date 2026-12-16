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

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// envMemoryMootRead is read by the agent runtime: "false" keeps the agent from recalling the Moot's memory.
const envMemoryMootRead = "KUBEMOOT_MEMORY_MOOT_READ"

// crewOnlyMemoryEnv tells the agents of an independent sub-crew formed with memory crew-only not to recall the Moot's
// memory, so the view they give does not rest on what the table already holds. It reads the sub-crew's own marker, set
// by the operator when it formed the crew, and sets nothing for any other agent: the Moot's memory is read as before.
func (r *AgentReconciler) crewOnlyMemoryEnv(ctx context.Context, agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	name := agent.Labels[labelCrew]
	if name == "" {
		return nil
	}
	crew := &kubemootv1alpha1.Crew{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: agent.Namespace, Name: name}, crew); err != nil {
		return nil
	}
	if crew.Annotations[annoMemoryScope] != string(kubemootv1alpha1.RecruitmentMemoryCrewOnly) {
		return nil
	}
	return []corev1.EnvVar{{Name: envMemoryMootRead, Value: "false"}}
}
