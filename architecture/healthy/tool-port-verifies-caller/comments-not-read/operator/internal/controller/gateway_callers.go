package controller

func (r *MCPGatewayReconciler) applyCallerScope(gw *Gateway) {
	// x-kubemoot-caller, the proxy and demo mode change nothing here
	if !isKubemootGateway(gw) || len(d.Spec.Template.Spec.Containers) == 0 {
		return
	}
	mount(gw)
}

func (r *MCPGatewayReconciler) syncCallerList(gw *Gateway) error {
	if !isKubemootGateway(gw) {
		return nil
	}
	callers, err := r.authzCallers(gw)
	if err != nil {
		return err
	}
	return write(gw, callers)
}
