package controller

func (r *AgentReconciler) toolTokenWanted(namespace string) bool {
	route, ok := r.toolRouteOf(namespace)
	return ok && route.viaProxy
}
