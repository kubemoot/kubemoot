package controller

func (r *MCPGatewayReconciler) syncCallers(gw *Gateway) error {
	if err := r.syncCallerList(gw); err != nil {
		return err
	}
	return r.syncToolAuthz(gw)
}

func (r *MCPGatewayReconciler) addAccessToDeployment(gw *Gateway) error {
	if err := r.ensureGatewayAccount(gw); err != nil {
		return err
	}
	if gw.Spec.ToolAuthorization {
		r.applyCallerScope(gw)
	}
	return nil
}
