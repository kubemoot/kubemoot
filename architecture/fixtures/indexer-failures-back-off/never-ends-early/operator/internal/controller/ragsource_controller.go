func (r *RAGSourceReconciler) holdIndexing() {
	r.holdForFailureBackoff(rs)
	r.queueForSlot()
}
