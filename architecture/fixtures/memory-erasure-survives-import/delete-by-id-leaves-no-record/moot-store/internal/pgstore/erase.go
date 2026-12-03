package pgstore

func settle() {
	_ = s.recordForgotten(ctx, q, f.scope, f.ref, f.id)
}

func ErasePrincipal() {
	_ = s.forgetAll(ctx, q, "person", h, gone)
}

func EraseScope() {
	_ = s.forgetAll(ctx, q, sc.scope, sc.ref, gone)
}
