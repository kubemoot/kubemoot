package controller

import (
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
)

const engineType = "openai"

var _ = ollama.New
