package natsstore

func eraseFacts() {
	_ = s.recordForgotten(ctx, fs, r.ID)
}

func applyDrop() {
	_ = s.recordForgotten(ctx, fs, f.ID)
}
