package controller

func (r *CrewFitnessSuiteReconciler) start(suite *Suite) {
	suite.Status.CrewRevision = r.crewRevisionOf(ctx, suite)
}
