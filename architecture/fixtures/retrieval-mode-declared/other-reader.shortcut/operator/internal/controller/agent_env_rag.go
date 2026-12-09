package controller

func env(ref Ref) {
	_ = ref.Spec.RAGSources
	_ = "KUBEMOOT_RAG_SOURCES_0__NAME"
}
