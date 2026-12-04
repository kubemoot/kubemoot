func (r *RAGSourceReconciler) holdIndexing() {
	r.queueForSlot()
	r.holdForFailureBackoff(rs)
}
