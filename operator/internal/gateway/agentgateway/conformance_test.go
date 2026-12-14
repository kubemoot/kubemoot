/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package agentgateway_test

import (
	"testing"

	"github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway/agtest"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/gatewaytest"
)

const proxyImage = "registry.k8s.io/kubectl@sha256:0bb95b2a450875fc8ceaea2f9987a99fe27c228846e2e00b93b65ebb0d59034e"

// TestRendererConforms is the seam's conformance suite. A new renderer is one more case here.
func TestRendererConforms(t *testing.T) {
	gatewaytest.Run(t, agtest.Case(proxyImage))
}
