package controller

func (r *MCPGatewayReconciler) applyCallerScope(gw *Gateway) {
	mount(gw)
}

func (r *MCPGatewayReconciler) syncCallerList(gw *Gateway) error {
	// x-kubemoot-caller, the proxy and demo mode change nothing here
	return write(gw)
}
