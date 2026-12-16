package controller

import ctrl "sigs.k8s.io/controller-runtime"

// Reconcile moves a request on the state it reads: a watch of the Recruitment, its Agents and the thread.
func (r *RecruitmentReconciler) Reconcile(req ctrl.Request) (ctrl.Result, error) {
	return ctrl.Result{RequeueAfter: 30 * time.Second}, r.step(req)
}
