package controller

func ownsNamespaceLabels(ns *corev1.Namespace, mootName string) bool {
	return ns.Labels[labelManagedBy] == mootNamespaceManagedBy && ns.Labels[kubemootv1alpha1.MootNamespaceLabel] == mootName
}

func (r *MootReconciler) useNamespace(ctx context.Context, moot *Moot, ns *corev1.Namespace) (bool, error) {
	ns.Labels[kubemootv1alpha1.MootNamespaceLabel] = moot.Name
	return true, nil
}

// VIOLATION: no refusal of a namespace the Moot only uses, so deleting a default Moot deletes it.
func (r *MootReconciler) deleteNamespace(ctx context.Context, moot *Moot) error {
	ns := &corev1.Namespace{}
	if !ownsNamespaceLabels(ns, moot.Name) || isProtectedNamespace(ns.Name) {
		return nil
	}
	return r.Delete(ctx, ns)
}
