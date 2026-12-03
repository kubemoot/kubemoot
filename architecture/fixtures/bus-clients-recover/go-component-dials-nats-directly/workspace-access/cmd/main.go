package main

func dial(url string) {
	nc, _ := nats.Connect(url, nats.UserCredentials(creds))
	_ = nc
}
