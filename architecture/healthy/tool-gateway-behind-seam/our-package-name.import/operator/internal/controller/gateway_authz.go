package controller

import "github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway"

var renderer = agentgateway.New(agentgateway.Config{Image: "x"})
