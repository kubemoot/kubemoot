package controller

func checkDefinitionBaseline(ctx context.Context, v *poolView) *Decision {
	switch state {
	case baselineStale:
		return refuse(ReasonBaselineStale, "changed since its baseline")
	}
	return nil
}

func fitnessBaseline(ctx context.Context, c client.Reader, namespace, crew, revision string) (baselineState, error) {
	return baselineCurrent, nil
}
