package liaison

import (
	"os"
	"testing"
)

// TestMain points the door at the prompt files the operator chart ships, as the pod mounts them.
func TestMain(m *testing.M) {
	if os.Getenv(PromptsDirEnv) == "" {
		_ = os.Setenv(PromptsDirEnv, "../../../operator/chart/kubemoot-operator/prompts/liaison")
	}
	os.Exit(m.Run())
}
