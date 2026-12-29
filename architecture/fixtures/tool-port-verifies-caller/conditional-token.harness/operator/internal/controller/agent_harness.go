package controller

func (r *AgentReconciler) harnessContract(agent *Agent, c *Contract) {
	if route, ok := r.toolRouteOf(agent); ok {
		c.Tools.ViaProxy = route.viaProxy
		if route.viaProxy {
			c.Tools.TokenFile = toolGatewayTokenFile
		}
	}
}

func (r *AgentReconciler) harnessPod(agent *Agent) {
	if r.toolTokenWanted(agent) {
		volume, mount := toolGatewayTokenWiring()
		add(volume, mount)
	}
}
