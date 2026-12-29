package controller

func (r *MCPGatewayReconciler) applyCallerScope(gw *Gateway) {
	if behindToolProxy(gw) {
		mount(gw)
	}
}

func (r *MCPGatewayReconciler) syncCallerList(gw *Gateway) error {
	return write(gw)
}
