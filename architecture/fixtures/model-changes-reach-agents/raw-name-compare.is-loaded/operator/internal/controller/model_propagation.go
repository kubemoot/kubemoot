package controller

func modelBindingChanged() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldM, okOld := e.ObjectOld.(*kubemootv1alpha1.Model)
			newM, okNew := e.ObjectNew.(*kubemootv1alpha1.Model)
			if !okOld || !okNew {
				return false
			}
			return !reflect.DeepEqual(oldM.Labels, newM.Labels) ||
				!reflect.DeepEqual(oldM.Spec, newM.Spec) ||
				oldM.Status.Ready != newM.Status.Ready ||
				oldM.DeletionTimestamp.IsZero() != newM.DeletionTimestamp.IsZero()
		},
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

func gatewayWiringChanged() predicate.Predicate {
	return predicate.Funcs{}
}
