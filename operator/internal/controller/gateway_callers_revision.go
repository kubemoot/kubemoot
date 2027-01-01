/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_callers_revision.go tells whether a running Kubemoot gateway holds the callers list the
// operator wrote: the kubelet puts a changed ConfigMap into a running pod later, and until then the
// gateway refuses, or limits, the callers the new list names.
package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	callersRevisionPath     = "/admin/callers/revision"
	messageCallersNotLoaded = "The gateway is running and has not yet loaded the current callers list"
)

// errNoRevisionRoute is a gateway image that does not serve the revision route.
var errNoRevisionRoute = errors.New("the gateway does not say which callers list it holds")

// callerListRevision is the revision of a callers list: the digest of the bytes the gateway reads.
func callerListRevision(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// callersLoaded reports whether the gateway holds the callers list of the wanted revision. A gateway
// that cannot tell (an image without the route) counts as holding it, so it is not held back forever.
// The check goes through the Service, so with several replicas it sees one of them.
func (r *MCPGatewayReconciler) callersLoaded(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, want string) bool {
	if !isKubemootGateway(gw) {
		return true
	}
	held, err := r.fetchCallersRevision(ctx, gw)
	if errors.Is(err, errNoRevisionRoute) {
		r.logNoRevisionRoute(ctx, gw)
		return true
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("The gateway's callers revision cannot be read", "error", err.Error())
		return false
	}
	return held == want
}

// logNoRevisionRoute says once for each gateway that its readiness does not cover the callers list.
func (r *MCPGatewayReconciler) logNoRevisionRoute(ctx context.Context, gw *kubemootv1alpha1.MCPGateway) {
	if _, said := r.noRevisionRoute.LoadOrStore(gw.UID, true); !said {
		logf.FromContext(ctx).Info("The gateway image does not say which callers list it holds, so the gateway is "+
			"reported Ready without that check", "gateway", gw.Name, "namespace", gw.Namespace)
	}
}

// fetchCallersRevision asks the gateway, on its admin port, which callers list it holds.
func (r *MCPGatewayReconciler) fetchCallersRevision(ctx context.Context, gw *kubemootv1alpha1.MCPGateway) (string, error) {
	resp, err := r.adminGet(ctx, gw, callersRevisionPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", errNoRevisionRoute
	default:
		return "", fmt.Errorf(gatewayAnswered, resp.Status)
	}
	var answer struct {
		Revision string `json:"revision"`
	}
	err = json.NewDecoder(resp.Body).Decode(&answer)
	return answer.Revision, err
}
