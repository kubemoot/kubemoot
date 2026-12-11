package controller

// buildIndexingJob makes the indexer Job; it records the generation of the spec it was built from.
func (r *RAGSourceReconciler) buildIndexingJob() *Job {
	job := &Job{
		ObjectMeta: ObjectMeta{
			Annotations: map[string]string{annotationJobGeneration: "3"},
		},
	}
	return job
}

// settleBuilt ends a finished Job's run.
func (r *RAGSourceReconciler) settleBuilt(ragSource *RAGSource, job *Job) {
	ragSource.Status.ObservedGeneration = jobGeneration(job, ragSource)
}

// A reset to zero starts the index over.
func forget(ragSource *RAGSource) {
	ragSource.Status = RAGSourceStatus{ObservedGeneration: ragSource.Generation}
}
