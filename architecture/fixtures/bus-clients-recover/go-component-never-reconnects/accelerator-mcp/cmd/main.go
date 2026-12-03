package main

func dial(url string) {
	nc, _ := natsconn.ForURL(url).Connect(nats.NoReconnect())
	_ = nc
}
