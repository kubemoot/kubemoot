package controller

func (r *AgentReconciler) buildDeployment(agent *Agent) {
	if r.toolTokenWanted(agent) && r.NetPol.GeneratesPolicies() {
		volume, mount := toolGatewayTokenWiring()
		add(volume, mount)
	}
}

func (r *AgentReconciler) buildEnvVars(agent *Agent) {
	route := r.toolRoute(agent)
	if route.kubemoot {
		add(corev1.EnvVar{Name: envToolGatewayTokenFile, Value: toolGatewayTokenFile})
	}
	if route.viaProxy {
		add(corev1.EnvVar{Name: envToolGatewayViaProxy})
	}
}
