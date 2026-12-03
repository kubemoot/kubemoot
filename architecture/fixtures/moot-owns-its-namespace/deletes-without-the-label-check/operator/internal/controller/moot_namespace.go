package controller

// stub of the Moot namespace code: only the pieces the rule reads.
func ownsNamespaceLabels(ns *corev1.Namespace, mootName string) bool {
	return ns.Labels[labelManagedBy] == mootNamespaceManagedBy && ns.Labels[kubemootv1alpha1.MootNamespaceLabel] == mootName
}

func (r *MootReconciler) deleteNamespace(ctx context.Context, moot *Moot) error {
	ns := &corev1.Namespace{}
	if isProtectedNamespace(ns.Name) {
		return nil
	}
	return r.Delete(ctx, ns) // VIOLATION: no ownsNamespaceLabels before the delete
}
