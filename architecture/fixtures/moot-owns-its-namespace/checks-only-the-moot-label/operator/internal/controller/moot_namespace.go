package controller

// VIOLATION: the label test ignores app.kubernetes.io/managed-by.
func ownsNamespaceLabels(ns *corev1.Namespace, mootName string) bool {
	return ns.Labels[kubemootv1alpha1.MootNamespaceLabel] == mootName
}

func (r *MootReconciler) deleteNamespace(ctx context.Context, moot *Moot) error {
	ns := &corev1.Namespace{}
	if !ownsNamespaceLabels(ns, moot.Name) || isProtectedNamespace(ns.Name) {
		return nil
	}
	return r.Delete(ctx, ns)
}
