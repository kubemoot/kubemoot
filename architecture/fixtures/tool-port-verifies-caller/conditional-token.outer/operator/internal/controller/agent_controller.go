package controller

func (r *AgentReconciler) buildDeployment(agent *Agent) {
	if r.toolTokenWanted(agent) {
		volume, mount := toolGatewayTokenWiring()
		add(volume, mount)
	}
}

func (r *AgentReconciler) buildEnvVars(agent *Agent) {
	route := r.toolRoute(agent)
	if agent.Spec.Replicas > 1 {
		if route.kubemoot {
			add(corev1.EnvVar{Name: envToolGatewayTokenFile, Value: toolGatewayTokenFile})
		}
	}
	if route.viaProxy {
		add(corev1.EnvVar{Name: envToolGatewayViaProxy})
	}
}
