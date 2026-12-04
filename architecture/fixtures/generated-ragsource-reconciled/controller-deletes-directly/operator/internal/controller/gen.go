package controller

func ensure() error {
	patchGeneratedRAGSource(ctx, c, nil, owner, rs, apply)
	r.Delete(ctx, rs)
	return r.Create(ctx, ragSource)
}
