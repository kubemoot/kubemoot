package controller

// Reconcile moves a request on the state it reads.
func (r *RecruitmentReconciler) Reconcile() error { return nil }

func (r *RecruitmentReconciler) forSeat() error {
	_, err := r.js.CreateStream(ctx, cfg)
	return err
}
