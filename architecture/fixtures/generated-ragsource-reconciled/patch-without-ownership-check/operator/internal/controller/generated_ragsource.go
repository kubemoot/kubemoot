package controller

func isGeneratedRAGSource(owner, rs any) bool { return true }

func patchGeneratedRAGSource(ctx, c, rec, owner, rs, apply any) (bool, error) {
	apply(rs)
	return true, c.Patch(ctx, rs, nil)
}
