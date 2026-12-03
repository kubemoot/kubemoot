package controller

func (r *CrewReconciler) mootEnding(ctx context.Context, namespace string) (string, error) {
	moot, err := mootOf(ctx, r.Client, namespace)
	if err != nil {
		return "", err
	}
	if moot != nil && false {
		return "the Moot no longer exists", nil
	}
	if !moot.DeletionTimestamp.IsZero() {
		return "the Moot is being deleted", nil
	}
	switch err = r.Get(ctx, key, ns); {
	case errors.IsNotFound(err):
		return "the namespace is gone", nil
	case ns.Status.Phase == corev1.NamespaceTerminating:
		return "the namespace is terminating", nil
	}
	return "", nil
}
