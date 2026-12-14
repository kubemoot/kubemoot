package cmd

import "github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway"

var _ = agentgateway.New(agentgateway.Config{})
