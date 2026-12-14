/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_callers.go gives the tool gateway what it needs to authorize every tool call: the
// callers it serves (each agent's ServiceAccount, its crew and its tool lists), derived from the
// Agent and Crew resources of the gateway's namespace and pushed to the gateway's admin port on
// every reconcile, and the right to check callers' tokens (a TokenReview).
package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sort"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// gatewayAudience is the audience of the ServiceAccount token an agent presents to the tool
	// gateway. A projected token for it cannot be replayed against the API server or another service.
	gatewayAudience = "kubemoot-mcp-gateway"
	// toolGatewayTokenDir and toolGatewayTokenFile are where an agent finds that token.
	toolGatewayTokenDir  = "/var/run/secrets/kubemoot-mcp-gateway"
	toolGatewayTokenName = "token"
	toolGatewayTokenFile = toolGatewayTokenDir + "/" + toolGatewayTokenName
	// toolGatewayTokenVolume is the projected volume of the token.
	toolGatewayTokenVolume = "mcp-gateway-token"
	// toolGatewayTokenSeconds is the token's lifetime; the kubelet renews it and the runtime re-reads the file.
	toolGatewayTokenSeconds = int64(3600)
	// envToolGatewayTokenFile names the token file for the agent runtime.
	envToolGatewayTokenFile = "KUBEMOOT_GATEWAY_TOKEN_FILE"
	// gatewayCallersPath is the admin route that replaces the gateway's caller registry.
	gatewayCallersPath = "/admin/callers"
	// defaultAgentAccount is the account an agent in no crew, naming none, runs as. The gateway
	// never admits it: every pod of the namespace that names no account shares it.
	defaultAgentAccount = "default"
)

// toolGatewayTokenWiring is the volume and mount that give an agent the token it presents to the tool gateway.
func toolGatewayTokenWiring() (corev1.Volume, corev1.VolumeMount) {
	seconds := toolGatewayTokenSeconds
	return corev1.Volume{
			Name: toolGatewayTokenVolume,
			VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
					Audience: gatewayAudience, ExpirationSeconds: &seconds, Path: toolGatewayTokenName,
				}}},
			}},
		},
		corev1.VolumeMount{Name: toolGatewayTokenVolume, MountPath: toolGatewayTokenDir, ReadOnly: true}
}

// gatewayCallerAgent is one agent's tool lists, as its runtime reads them.
type gatewayCallerAgent struct {
	EnabledTools  []string `json:"enabledTools,omitempty"`
	DisabledTools []string `json:"disabledTools,omitempty"`
}

// gatewayCaller is one ServiceAccount the gateway admits and the agents that run as it. The
// gateway cannot tell two agents of one crew apart (they share the crew's account), so a tool is
// allowed when any of them may call it.
type gatewayCaller struct {
	Namespace      string               `json:"namespace"`
	ServiceAccount string               `json:"serviceAccount"`
	Crew           string               `json:"crew"`
	Agents         []gatewayCallerAgent `json:"agents"`
}

// gatewayCallerRegistry is the body of PUT /admin/callers.
type gatewayCallerRegistry struct {
	Callers []gatewayCaller `json:"callers"`
}

// buildCallerRegistry derives the registry from the Agents of the gateway's namespace. An agent
// that runs as the namespace's default account is left out: the account names no crew.
func buildCallerRegistry(ctx context.Context, c client.Reader, cache *ConfigCache, namespace string) (gatewayCallerRegistry, error) {
	agents := &kubemootv1alpha1.AgentList{}
	if err := c.List(ctx, agents, client.InNamespace(namespace)); err != nil {
		return gatewayCallerRegistry{}, err
	}
	byAccount := map[string]*gatewayCaller{}
	for i := range agents.Items {
		agent := &agents.Items[i]
		if !agent.DeletionTimestamp.IsZero() {
			continue
		}
		account := agentAccount(agent)
		if account == "" || account == defaultAgentAccount {
			continue
		}
		tools := resolveAgentWorkspace(ctx, c, cache, agent).tools
		caller, ok := byAccount[account]
		if !ok {
			caller = &gatewayCaller{Namespace: namespace, ServiceAccount: account, Crew: agent.Labels[labelCrew]}
			byAccount[account] = caller
		}
		caller.Agents = append(caller.Agents, gatewayCallerAgent{
			EnabledTools: slices.Clone(tools.enabled), DisabledTools: slices.Clone(tools.disabled)})
	}
	return orderedRegistry(byAccount), nil
}

// agentAccount is the ServiceAccount an agent's pod runs as.
func agentAccount(agent *kubemootv1alpha1.Agent) string {
	named := ""
	if agent.Spec.Deployment != nil {
		named = agent.Spec.Deployment.ServiceAccountName
	}
	return agentServiceAccount(agent, named)
}

// orderedRegistry lists the callers by account, and each caller's agents by their lists, so the
// same state always renders the same body.
func orderedRegistry(byAccount map[string]*gatewayCaller) gatewayCallerRegistry {
	out := gatewayCallerRegistry{Callers: make([]gatewayCaller, 0, len(byAccount))}
	for _, caller := range byAccount {
		slices.SortFunc(caller.Agents, func(a, b gatewayCallerAgent) int {
			return slices.Compare(append(slices.Clone(a.EnabledTools), a.DisabledTools...),
				append(slices.Clone(b.EnabledTools), b.DisabledTools...))
		})
		out.Callers = append(out.Callers, *caller)
	}
	slices.SortFunc(out.Callers, func(a, b gatewayCaller) int {
		return compareStrings(a.ServiceAccount, b.ServiceAccount)
	})
	return out
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// syncCallerRegistry replaces the caller registry of every ready gateway pod with the one the
// namespace's Agents declare now. It runs on every reconcile; the Agent and Crew watches start one
// on every change, so an edit of enabledTools reaches the gateway without a restart, and the
// EndpointSlice watch starts one when a gateway pod becomes ready, so a pod that restarted or a
// replica that was added is given the registry the moment it can take it. A pod that has none
// refuses every call until its push lands. Each ready pod is pushed to by its own address, because
// the Service would reach only one of them; a pod that is not ready is skipped, and is pushed to
// when its slice says it is ready.
func (r *MCPGatewayReconciler) syncCallerRegistry(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) error {
	if !gatewayHasAdminPort(gateway) {
		return nil
	}
	token, err := r.getAdminAPIToken(ctx, gateway)
	if err != nil {
		return fmt.Errorf("reading the admin token, not pushing callers without it: %w", err)
	}
	registry, err := buildCallerRegistry(ctx, r.Client, r.ConfigCache, gateway.Namespace)
	if err != nil {
		return fmt.Errorf("deriving the callers: %w", err)
	}
	body, err := json.Marshal(registry)
	if err != nil {
		return err
	}
	addresses, err := r.readyGatewayAddresses(ctx, gateway)
	if err != nil {
		return err
	}
	var failures []error
	for _, address := range addresses {
		url := fmt.Sprintf("http://%s%s", net.JoinHostPort(address, strconv.Itoa(int(gatewayAdminPort(gateway)))), gatewayCallersPath)
		if err := r.putCallers(ctx, url, token, body); err != nil {
			failures = append(failures, fmt.Errorf("pod %s: %w", address, err))
		}
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	logf.FromContext(ctx).V(1).Info("Pushed the caller registry", "gateway", gateway.Name,
		"callers", len(registry.Callers), "pods", len(addresses))
	return nil
}

// putCallers sends one registry to one gateway pod; a refusal is an error.
func (r *MCPGatewayReconciler) putCallers(ctx context.Context, url, token string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", bearerPrefix+token)
	resp, err := r.httpClientOrDefault().Do(req)
	if err != nil {
		return fmt.Errorf("pushing the callers: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("the gateway refused the callers: %s %s", resp.Status, detail)
	}
	return nil
}

// readyGatewayAddresses are the addresses of the gateway Service's ready endpoints, sorted and
// without repeats. An endpoint that does not state readiness counts as ready, as Kubernetes
// defines it; a terminating one reports not ready.
func (r *MCPGatewayReconciler) readyGatewayAddresses(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) ([]string, error) {
	list := &discoveryv1.EndpointSliceList{}
	if err := r.List(ctx, list, client.InNamespace(gateway.Namespace),
		client.MatchingLabels{discoveryv1.LabelServiceName: gateway.Name}); err != nil {
		return nil, fmt.Errorf("listing the gateway's endpoints: %w", err)
	}
	return readySliceAddresses(list.Items), nil
}

func readySliceAddresses(list []discoveryv1.EndpointSlice) []string {
	seen := map[string]bool{}
	var out []string
	for i := range list {
		for _, ep := range list[i].Endpoints {
			if ep.Conditions.Ready != nil && !*ep.Conditions.Ready {
				continue
			}
			for _, address := range ep.Addresses {
				if !seen[address] {
					seen[address] = true
					out = append(out, address)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// gatewayEndpointsBecameReady lets an EndpointSlice event through only when the set of ready
// addresses changed, so a pod that became ready is pushed to and routine slice updates are not.
func gatewayEndpointsBecameReady() predicate.Predicate {
	ready := func(o client.Object) []string {
		if slice, ok := o.(*discoveryv1.EndpointSlice); ok {
			return readySliceAddresses([]discoveryv1.EndpointSlice{*slice})
		}
		return nil
	}
	return predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return len(ready(e.Object)) > 0 },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			before, after := ready(e.ObjectOld), ready(e.ObjectNew)
			return len(after) > 0 && !slices.Equal(before, after)
		},
	}
}

// gatewayForEndpointSlice maps a slice of a Service to the gateway of the same name in its namespace.
func (r *MCPGatewayReconciler) gatewayForEndpointSlice(_ context.Context, obj client.Object) []reconcile.Request {
	name := obj.GetLabels()[discoveryv1.LabelServiceName]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: name}}}
}

// gatewayTokenReviewName names the ClusterRole and binding that let one gateway check callers' tokens.
func gatewayTokenReviewName(gateway *kubemootv1alpha1.MCPGateway) string {
	return boundedName("mcp-gateway-" + gateway.Namespace + "-" + gateway.Name + "-tokenreview")
}

// ensureGatewayTokenReview gives the gateway's ServiceAccount the one right it needs to check a
// caller's token: create TokenReviews. The role names that and nothing else, and the binding names
// that one account.
func (r *MCPGatewayReconciler) ensureGatewayTokenReview(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) error {
	name := gatewayTokenReviewName(gateway)
	labels := map[string]string{labelManagedBy: managedByValue, labelInstance: gateway.Name}
	cr := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, cr, func() error {
		cr.Labels = labels
		cr.Rules = []rbacv1.PolicyRule{{
			APIGroups: []string{authenticationGroup}, Resources: []string{tokenReviewsResource}, Verbs: []string{"create"}}}
		return nil
	}); err != nil {
		return err
	}
	crb := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, crb, func() error {
		crb.Labels = labels
		crb.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: kindClusterRole, Name: name}
		crb.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind,
			Name: credentialBrokerAccountName(gateway.Name), Namespace: gateway.Namespace}}
		return nil
	})
	return err
}

// deleteGatewayTokenReview removes the cluster-scoped role and binding, which no owner reference
// collects because they live outside any namespace.
func (r *MCPGatewayReconciler) deleteGatewayTokenReview(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) error {
	name := gatewayTokenReviewName(gateway)
	for _, obj := range []client.Object{
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}},
		&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}},
	} {
		if err := r.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
