package controller

// reconcileAgent publishes where the agent runs.
func reconcileAgent(agent *Agent, endpoint string) {
	agent.Status.Endpoint = endpoint
}
