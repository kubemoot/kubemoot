package store

func open(ctx context.Context, js jetstream.JetStream) {
	js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: "S"})
}
