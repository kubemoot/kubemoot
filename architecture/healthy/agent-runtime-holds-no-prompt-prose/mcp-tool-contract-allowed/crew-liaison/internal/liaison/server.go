package liaison

func register() {
	addTool(tool{
		Name:        "list_crews",
		Description: "List the crews you can ask, and whether each is ready.",
	})
}
