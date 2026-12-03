package controller

func (r *CrewReconciler) handleDeletion(ctx context.Context, crew *Crew) (ctrl.Result, error) {
	if err := r.retireMemoryUnlessMootEnds(ctx, crew); err != nil {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func (r *CrewReconciler) retireMemoryUnlessMootEnds(ctx context.Context, crew *Crew) error {
	if err := r.retireCrewMemory(ctx, crew); err == nil {
		return nil
	}
	why, err := r.mootEnding(ctx, crew.Namespace)
	if err != nil {
		return err
	}
	if why != "" {
		r.warn(crew, "MemoryPromotionSkipped", "skipped: "+why)
	}
	return nil
}
