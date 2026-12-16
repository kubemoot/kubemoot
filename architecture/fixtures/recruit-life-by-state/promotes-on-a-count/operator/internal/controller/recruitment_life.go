package controller

// stepLife follows the crew's open threads: a recruit sleeps when it has none and wakes when one opens.
func (r *RecruitmentReconciler) stepLife(rec *Recruitment) error { return r.followThread(rec) }

// promote makes the recruits standing members of the crew; only a person sets the annotation.
func (r *RecruitmentReconciler) promote(rec *Recruitment) error { return r.settle(rec) }

func (r *RecruitmentReconciler) maybePromote(rec *Recruitment) error {
	if rec.Status.Uses >= promoteAfter {
		return r.promote(rec)
	}
	return nil
}
