package controller

func (r *AgentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	agent := &kubemootv1alpha1.Agent{}
	if err := r.Get(ctx, req.NamespacedName, agent); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if handled, err := r.reconcileBeforeWorkload(ctx, agent); err != nil || handled {
		return ctrl.Result{}, err
	}

	picks := r.resolvePicks(ctx, agent)
	if err := r.reconcileDeployment(ctx, agent, picks); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// reconcileBeforeWorkload does what an Agent gets before any workload is built, and reports whether that was
// all: a template gets its condition and nothing else.
func (r *AgentReconciler) reconcileBeforeWorkload(ctx context.Context, agent *kubemootv1alpha1.Agent) (bool, error) {
	if isTemplate(agent) {
		return true, r.reconcileTemplate(ctx, agent)
	}
	return false, nil
}

// crewHasAnalysts reports whether any Agent in the namespace declares
// discuss-role=analyst. A crew maps to a namespace, so a namespace-scoped list
// is the crew roster. The coordinator uses this to keep the REVIEW phase (where
// analysts self-select) instead of taking the single-agree fast path.
func (r *AgentReconciler) crewHasAnalysts(ctx context.Context, namespace string) bool {
	list := &kubemootv1alpha1.AgentList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return false
	}
	for i := range list.Items {
		if list.Items[i].Spec.DiscussRole == "analyst" && !isTemplate(&list.Items[i]) {
			return true
		}
	}
	return false
}
