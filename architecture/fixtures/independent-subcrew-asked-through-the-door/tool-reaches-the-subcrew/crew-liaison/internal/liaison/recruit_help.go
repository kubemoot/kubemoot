package liaison

func askForHelp(door poster, purpose string) error {
	return door.post("/api/v1/peers/ask", purpose)
}
