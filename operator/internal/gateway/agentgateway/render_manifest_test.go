/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package agentgateway_test

import (
	"os"
	"path/filepath"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

const (
	envRenderOut = "KUBEMOOT_RENDER_OUT"
)

// TestWriteRenderedManifests writes the render the kind test applies: the three callers and two
// servers of test/e2e/agentgateway/run.sh, as one YAML stream. It does nothing unless the script asks.
func TestWriteRenderedManifests(t *testing.T) {
	out := os.Getenv(envRenderOut)
	if out == "" {
		t.Skip(envRenderOut + " is not set: the kind test asks for this render")
	}
	in := gateway.Input{
		Name: "crew", Namespace: "agw-test", Port: 8080, Issuer: os.Getenv("KUBEMOOT_RENDER_ISSUER"),
		Servers: []gateway.Server{{Name: "everything", Host: "everything.tools.svc.cluster.local", Port: 3001,
			Transport: gateway.TransportStreamableHTTP}},
		Callers: []gateway.Caller{
			{Namespace: "crew-a", ServiceAccount: "agent-one", Grants: []gateway.Grant{{Server: "everything",
				Rules: []gateway.ToolRule{{Names: []string{"echo", "get-sum"}}}}}},
			{Namespace: "crew-b", ServiceAccount: "agent-two", Grants: []gateway.Grant{{Server: "everything",
				Rules: []gateway.ToolRule{{Names: []string{"get-env"}}}}}},
		},
	}
	if os.Getenv("KUBEMOOT_RENDER_WITHOUT") != "" {
		in.Callers = in.Callers[:1]
	}
	objs := render(t, in)
	var doc []byte
	for _, o := range objs {
		b, err := yaml.Marshal(o.Object)
		if err != nil {
			t.Fatal(err)
		}
		doc = append(doc, []byte("---\n")...)
		doc = append(doc, b...)
	}
	if err := os.WriteFile(filepath.Clean(out), doc, 0o600); err != nil {
		t.Fatal(err)
	}
}
