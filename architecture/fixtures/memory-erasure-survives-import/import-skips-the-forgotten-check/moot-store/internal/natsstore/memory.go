package natsstore

func Write() {
	_, _ = s.isForgotten(ctx, fs, f.ID)
}

func DeleteFact() {
	_ = s.recordForgotten(ctx, fs, rec.ID)
}
