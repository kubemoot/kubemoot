package controller

func ownsNamespaceLabels(ns *corev1.Namespace, mootName string) bool {
	return ns.Labels[labelManagedBy] == mootNamespaceManagedBy && ns.Labels[kubemootv1alpha1.MootNamespaceLabel] == mootName
}

// VIOLATION: a default Moot that labels its namespace with both labels is a default Moot that deletes it.
func (r *MootReconciler) useNamespace(ctx context.Context, moot *Moot, ns *corev1.Namespace) (bool, error) {
	markMootNamespace(ns, moot.Name)
	ns.Labels[kubemootv1alpha1.MootNamespaceLabel] = moot.Name
	return true, nil
}

func (r *MootReconciler) deleteNamespace(ctx context.Context, moot *Moot) error {
	ns := &corev1.Namespace{}
	if moot.Status.NamespaceOrigin == kubemootv1alpha1.MootNamespaceUsed || !ownsNamespaceLabels(ns, moot.Name) || isProtectedNamespace(ns.Name) {
		return nil
	}
	return r.Delete(ctx, ns)
}
