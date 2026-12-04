package controller

func ensure() error {
	return r.Create(ctx, ragSource)
}
