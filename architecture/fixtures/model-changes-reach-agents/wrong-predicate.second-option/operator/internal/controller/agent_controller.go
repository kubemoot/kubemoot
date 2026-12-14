package controller

// SetupWithManager registers the reconciler.
func (r *AgentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Scheme = mgr.GetScheme()
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Agent{}).
		Owns(&appsv1.Deployment{}).
		Watches(
			&kubemootv1alpha1.Model{},
			enqueueNamespaceAgents[*kubemootv1alpha1.Model](mgr.GetClient(), "Model"),
			builder.WithPredicates(modelBindingChanged()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{}),
		).
		Watches(
			&kubemootv1alpha1.MCPGateway{},
			enqueueNamespaceAgents[*kubemootv1alpha1.MCPGateway](mgr.GetClient(), "MCPGateway"),
			builder.WithPredicates(gatewayWiringChanged()),
		).
		Complete(r)
}
