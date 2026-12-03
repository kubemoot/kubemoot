package natskv

func open(js nats.JetStreamContext) {
	js.CreateKeyValue(&nats.KeyValueConfig{Bucket: "kubemoot_scheduled_alpha"})
}
