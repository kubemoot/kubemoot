package controller

func isGeneratedRAGSource(owner, rs any) bool { return metav1.IsControlledBy(rs, owner) }

func patchGeneratedRAGSource(ctx, c, rec, owner, rs, apply any) (bool, error) {
	if !isGeneratedRAGSource(owner, rs) {
		return false, nil
	}
	return true, c.Patch(ctx, rs, nil)
}

func deleteGeneratedRAGSource(ctx, c, owner, rs any) bool {
	return metav1.IsControlledBy(rs, owner) && c.Delete(ctx, rs) == nil
}
