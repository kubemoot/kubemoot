package controller

// Reconcile moves a request on the state it reads.
func (r *RecruitmentReconciler) Reconcile() error { return nil }

func (r *RecruitmentReconciler) start(rec *Recruitment) {
	r.seedMemoryFrom(rec.Spec.Crew)
}
