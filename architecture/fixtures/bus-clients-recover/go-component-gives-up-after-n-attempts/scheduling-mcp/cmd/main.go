package main

func dial(url string) {
	nc, _ := natsconn.ForURL(url).Connect(nats.MaxReconnects(5))
	_ = nc
}
