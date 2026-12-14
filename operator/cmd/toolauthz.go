/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/kubemoot/kubemoot/operator/internal/controller"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway"
)

// toolAuthzFlags turn on the per-call tool authorization of the MCP gateways.
type toolAuthzFlags struct {
	// jwksProxyImage is the digest-pinned image of the JWKS proxy. Empty leaves the feature off.
	jwksProxyImage string
	// issuer is the issuer of the cluster's ServiceAccount tokens. Empty reads it from the operator's own token.
	issuer string
	// tokenFile is the operator's own token, which names that issuer.
	tokenFile string
}

func registerToolAuthzFlags(f *toolAuthzFlags) {
	flag.StringVar(&f.jwksProxyImage, "tool-authz-jwks-image", "",
		"The image, pinned by digest, of the proxy that serves the cluster's token signing keys to the tool gateway. "+
			"Setting it turns on per-call tool authorization; empty leaves it off.")
	flag.StringVar(&f.issuer, "tool-authz-issuer", "",
		"The issuer of the cluster's ServiceAccount tokens. Empty reads it from the operator's own token.")
	flag.StringVar(&f.tokenFile, "tool-authz-token-file", gateway.DefaultTokenFile,
		"The operator's own ServiceAccount token, read for the issuer when none is given.")
}

// newToolAuthz is the tool gateway seam with the agentgateway renderer behind it, or nil when the feature is off.
func newToolAuthz(f toolAuthzFlags) (*controller.ToolAuthz, error) {
	if f.jwksProxyImage == "" {
		return nil, nil
	}
	issuer := f.issuer
	if issuer == "" {
		var err error
		if issuer, err = gateway.IssuerFromFile(f.tokenFile); err != nil {
			return nil, fmt.Errorf("reading the token issuer from %s: %w", f.tokenFile, err)
		}
	}
	return &controller.ToolAuthz{
		Renderer: agentgateway.New(agentgateway.Config{JWKSProxyImage: f.jwksProxyImage,
			ControllerNamespace: controller.OperatorNamespace()}),
		Issuer: issuer,
	}, nil
}

// mustToolAuthz is newToolAuthz, and the operator does not start when it was asked for and cannot.
func mustToolAuthz(f toolAuthzFlags) *controller.ToolAuthz {
	authz, err := newToolAuthz(f)
	if err != nil {
		setupLog.Error(err, "Tool call authorization is on but cannot start")
		os.Exit(1)
	}
	return authz
}
