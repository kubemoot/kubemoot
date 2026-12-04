func (r *RAGSourceReconciler) holdIndexing() {
	r.queueForSlot()
}
