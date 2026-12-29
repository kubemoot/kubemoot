package controller

func (r *MCPGatewayReconciler) applyCallerScope(gw *Gateway) {
	mount(gw)
}

func (r *MCPGatewayReconciler) syncCallerList(gw *Gateway) error {
	return write(gw)
}
