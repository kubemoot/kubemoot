package controller

import (
	"context"
	"net/http"
	"strings"
)

// syncWithAgent sends the question to an agent's own endpoint.
func syncWithAgent(ctx context.Context, agent *Agent, prompt string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agent.Status.Endpoint+"/chat", strings.NewReader(prompt))
	if err != nil {
		return err
	}
	_, err = http.DefaultClient.Do(req)
	return err
}
