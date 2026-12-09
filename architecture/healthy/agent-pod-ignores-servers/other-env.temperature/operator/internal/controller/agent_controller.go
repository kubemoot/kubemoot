package controller

// baseAgentEnvVars is the environment every agent pod starts with: its identity, never its model.
func baseAgentEnvVars(agent *Agent, crew string, port int32) []corev1.EnvVar {
	return []corev1.EnvVar{{Name: "KUBEMOOT_AGENT_NAME", Value: agent.Name}, {Name: "KUBEMOOT_CREW", Value: crew}, {Name: "KUBEMOOT_MODEL_TEMPERATURE", Value: "0.2"}, {Name: "KUBEMOOT_MODEL_MAX_TOKENS", Value: "512"}}
}

func (r *AgentReconciler) buildEnvVars(ctx context.Context, agent *Agent, port int32) []corev1.EnvVar {
	return baseAgentEnvVars(agent, "", port)
}

func podLabels(agent *Agent) map[string]string {
	return map[string]string{"app": agent.Name}
}

// ensureDeployment seeds the pod's model env once: the existing Deployment's picks, the current ones only on creation.
func (r *AgentReconciler) ensureDeployment(ctx context.Context, agent *Agent, mulling, triage *modelPick) error {
	seedM, seedT := seedPicks(existing, created, mulling, triage)
	env := append(r.buildEnvVars(ctx, agent, 8080), modelSeedEnvVars(seedM, seedT)...)
	return r.apply(ctx, env)
}

// ensurePolicyConfigMap writes the policy and the model binding the pod reads at call time.
func (r *AgentReconciler) ensurePolicyConfigMap(ctx context.Context, agent *Agent, mulling, triage *modelPick, name string) error {
	data := map[string]string{keySystemTxt: "prompt"}
	data[keyModelBinding] = modelBindingData(mulling, triage)
	return r.write(ctx, name, data)
}
