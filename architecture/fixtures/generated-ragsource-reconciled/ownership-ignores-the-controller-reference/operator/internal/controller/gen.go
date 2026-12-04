package controller

func ensure() error {
	patchGeneratedRAGSource(ctx, c, nil, owner, rs, apply)
	return r.Create(ctx, ragSource)
}
