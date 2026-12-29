package controller

func (r *MCPGatewayReconciler) applyCallerScope(gw *Gateway) {
	// x-kubemoot-caller, the proxy and demo mode change nothing here
	mount(gw)
}

func (r *MCPGatewayReconciler) syncCallerList(gw *Gateway) error {
	return write(gw)
}
