package controller

// Reconcile moves a request on the state it reads.
func (r *RecruitmentReconciler) Reconcile() error { return nil }

func (r *RecruitmentReconciler) join(rec *Recruitment) {
	r.grantParentStreams(rec)
}
