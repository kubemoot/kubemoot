package controller

func isGeneratedRAGSource(owner, rs any) bool { return rs.Labels["x"] == "y" }

func patchGeneratedRAGSource(ctx, c, rec, owner, rs, apply any) (bool, error) {
	if !isGeneratedRAGSource(owner, rs) {
		return false, nil
	}
	return true, c.Patch(ctx, rs, nil)
}
