package controller

func coldStart(purger interface{ EraseCrew(ctx context.Context, crew string) error }) {
	_ = purger.EraseCrew(context.Background(), "pilot")
}
