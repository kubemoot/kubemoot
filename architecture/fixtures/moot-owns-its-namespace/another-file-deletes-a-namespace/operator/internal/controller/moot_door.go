package controller

// VIOLATION: a second place deletes a namespace, with no ownership check.
func (r *MootReconciler) cleanUp(ctx context.Context, ns *corev1.Namespace) error {
	return r.Delete(ctx, ns)
}
