package pgstore

func Write() {
	_, _ = s.isForgotten(ctx, q, sc, f.ID)
}

func DeleteFact() {
	_ = s.recordForgotten(ctx, q, sc.scope, sc.ref, id)
}
