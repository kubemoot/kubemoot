package liaison

func askForHelp(door poster, purpose string) error {
	return door.post("/api/v1/recruitments/request", purpose)
}
