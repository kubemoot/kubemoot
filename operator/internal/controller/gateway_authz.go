/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_authz.go applies what the gateway seam renders. The operator names no gateway product
// here: a gateway.Renderer turns the live Agents, Crew, MCPServers and ServiceAccounts into
// objects, and this file creates, updates and removes them. Every reconcile renders again, so
// the objects follow the resources and nothing outlives them: an object the render no longer
// returns is deleted, and a gateway with no callers renders a policy that allows no tool.
package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways;httproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterrolebindings,verbs=get;list;watch;create;update;patch;delete

const (
	// labelToolAuthz and labelToolAuthzNamespace name the MCPGateway an authorization object serves.
	labelToolAuthz          = "kubemoot.ai/tool-authz"
	labelToolAuthzNamespace = "kubemoot.ai/tool-authz-namespace"
	// annotationRenderedHash records the hash of what was rendered, so an object is written only
	// when the render changed, not each time the API server fills in a default.
	annotationRenderedHash = "kubemoot.ai/rendered-hash"

	// ConditionToolAuthzReady reports whether the gateway's tool authorization objects are applied.
	ConditionToolAuthzReady = "ToolAuthzReady"
	reasonToolAuthzApplied  = "Applied"
	reasonProductMissing    = "GatewayProductNotInstalled"
	reasonToolAuthzFailed   = "ApplyFailed"
	// reasonProxyLost marks a gateway whose proxy was in force and whose CRDs went missing: the
	// condition is False but the proxy path stays in force (see toolAuthzActive).
	reasonProxyLost = "ProxyLost"
	// toolAuthzAlsoAtGateway is the part of the ready message that says the proxy's check is not the
	// only one: the gateway behind it verifies the caller's token on every request.
	toolAuthzAlsoAtGateway = "the gateway verifies the caller's token again, so a pod that reaches it directly is checked too"
)

// ToolAuthz is the tool gateway seam as the operator uses it. A nil value, or one with no Renderer,
// turns the whole feature off: no object is rendered and no agent gets a token.
type ToolAuthz struct {
	Renderer gateway.Renderer
	// Issuer is the issuer of the cluster's ServiceAccount tokens.
	Issuer string
}

// Enabled reports whether tool authorization is on.
func (a *ToolAuthz) Enabled() bool { return a != nil && a.Renderer != nil }

// syncToolAuthz renders and applies the authorization objects of one gateway and records the
// outcome as a condition. A cluster without the gateway product's CRDs is a state, not a failure: the
// condition says so and the gateway otherwise reconciles as before.
func (r *MCPGatewayReconciler) syncToolAuthz(ctx context.Context, gw *kubemootv1alpha1.MCPGateway,
	servers []kubemootv1alpha1.MCPServer) error {
	if !r.ToolAuthz.Enabled() || !isKubemootGateway(gw) {
		return nil
	}
	in, err := r.buildAuthzInput(ctx, gw, servers)
	if err == nil {
		err = r.applyRendered(ctx, gw, in)
	}
	r.recordToolAuthz(gw, err)
	return err
}

func (r *MCPGatewayReconciler) recordToolAuthz(gw *kubemootv1alpha1.MCPGateway, err error) {
	previous := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	cond := metav1.Condition{Type: ConditionToolAuthzReady, Status: metav1.ConditionTrue, Reason: reasonToolAuthzApplied,
		Message:            "every tool call is checked by " + r.ToolAuthz.Renderer.Name() + "; " + toolAuthzAlsoAtGateway,
		ObservedGeneration: gw.Generation}
	switch {
	case err == nil:
	case meta.IsNoMatchError(err):
		r.recordProductMissing(gw, previous, &cond)
	case proxyWasInForce(previous):
		keepAfterFailedApply(previous, &cond, err)
	default:
		cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, reasonToolAuthzFailed, err.Error()
	}
	meta.SetStatusCondition(&gw.Status.Conditions, cond)
}

// keepAfterFailedApply keeps the state of a gateway whose proxy was in force through a failed apply (a
// conflict, an unreachable API server): it must not flip the agents and the network policy back to
// the unchecked path and restart the gateway. What was applied still holds, and so does the
// generation it was applied for.
func keepAfterFailedApply(previous, cond *metav1.Condition, err error) {
	cond.Status, cond.Reason = previous.Status, reasonToolAuthzFailed
	if previous.Reason == reasonProxyLost {
		cond.Reason = reasonProxyLost
	}
	cond.ObservedGeneration = previous.ObservedGeneration
	cond.Message = "the last apply failed and is retried; the objects applied before still hold: " + err.Error()
}

// proxyWasInForce reports whether the condition says the proxy is, or was until it went missing, in
// front of the gateway: the state the tool port stays closed in.
func proxyWasInForce(c *metav1.Condition) bool {
	return c != nil && (c.Status == metav1.ConditionTrue || c.Reason == reasonProxyLost)
}

// recordProductMissing sets the condition for a cluster without the product's CRDs. Before the proxy
// was ever in force it is a state (agents call the gateway directly, as before). After it was, losing
// the proxy must not open the direct path: the condition becomes ProxyLost, the network policy and
// caller scoping stay, agents' tool calls fail until the proxy is back, and an event says so.
func (r *MCPGatewayReconciler) recordProductMissing(gw *kubemootv1alpha1.MCPGateway, previous, cond *metav1.Condition) {
	name := r.ToolAuthz.Renderer.Name()
	cond.Status = metav1.ConditionFalse
	if proxyWasInForce(previous) {
		cond.Reason = reasonProxyLost
		cond.Message = "the CRDs of " + name + " are gone after tool authorization was in force; agents stay pointed at the proxy, so their tool calls fail until " + name + " is back"
		if previous.Reason != reasonProxyLost {
			r.eventToolAuthz(gw, reasonProxyLost, cond.Message)
		}
		return
	}
	cond.Reason = reasonProductMissing
	cond.Message = "the CRDs of " + name + " are not installed; no tool call is checked by it, and agents call the gateway directly"
	if previous == nil || previous.Reason != reasonProductMissing {
		r.eventToolAuthz(gw, reasonProductMissing, cond.Message)
	}
}

// eventToolAuthz tells the gateway's owner that tool authorization is not in force.
func (r *MCPGatewayReconciler) eventToolAuthz(gw *kubemootv1alpha1.MCPGateway, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(gw, nil, corev1.EventTypeWarning, reason, "Reconcile", "%s", message)
	}
}

// toolAuthzActive reports whether the gateway's tool calls go through the product's proxy: tool
// authorization is on, the gateway is Kubemoot's own and its ToolAuthzReady condition is True. The
// endpoint agents call, their token and the network policy of the tool port switch together on this,
// and only once the proxy's objects are applied, so no agent is pointed at a proxy that is not there.
// Once in force it stays so while the proxy is lost (ProxyLost): the direct path opens only when
// tool authorization is turned off, never because the proxy went away.
func toolAuthzActive(authz *ToolAuthz, gw *kubemootv1alpha1.MCPGateway) bool {
	if !authz.Enabled() || !isKubemootGateway(gw) {
		return false
	}
	return proxyWasInForce(meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady))
}

// applyRendered renders the input and makes the cluster match it.
func (r *MCPGatewayReconciler) applyRendered(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, in gateway.Input) error {
	objs, err := r.ToolAuthz.Renderer.Render(in)
	if err != nil {
		return fmt.Errorf("rendering the tool gateway: %w", err)
	}
	keep := map[string]bool{}
	for _, obj := range objs {
		if err := r.applyOne(ctx, gw, obj); err != nil {
			return fmt.Errorf("%s %s: %w", obj.GetKind(), obj.GetName(), err)
		}
		keep[renderedKey(obj.GroupVersionKind(), obj.GetName())] = true
	}
	return r.pruneRendered(ctx, gw, keep)
}

func renderedKey(gvk schema.GroupVersionKind, name string) string { return gvk.String() + "/" + name }

func authzLabels(gw *kubemootv1alpha1.MCPGateway) map[string]string {
	return map[string]string{labelManagedBy: managedByValue, labelToolAuthz: gw.Name, labelToolAuthzNamespace: gw.Namespace}
}

// applyOne creates the object, or updates it when its rendered form changed.
func (r *MCPGatewayReconciler) applyOne(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, desired gateway.Object) error {
	hash, err := renderedHash(desired)
	if err != nil {
		return err
	}
	labels := desired.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	for k, v := range authzLabels(gw) {
		labels[k] = v
	}
	desired.SetLabels(labels)
	desired.SetAnnotations(map[string]string{annotationRenderedHash: hash})
	if desired.GetNamespace() != "" {
		if err := controllerutil.SetControllerReference(gw, desired, r.Scheme); err != nil {
			return err
		}
	}
	live := &unstructured.Unstructured{}
	live.SetGroupVersionKind(desired.GroupVersionKind())
	err = r.Get(ctx, client.ObjectKeyFromObject(desired), live)
	switch {
	case apierrors.IsNotFound(err):
		return r.Create(ctx, desired)
	case err != nil:
		return err
	case live.GetAnnotations()[annotationRenderedHash] == hash:
		return nil
	}
	desired.SetResourceVersion(live.GetResourceVersion())
	return r.Update(ctx, desired)
}

// renderedHash is the hash of an object as rendered, before the operator adds its labels and owner.
func renderedHash(obj gateway.Object) (string, error) {
	raw, err := json.Marshal(obj.Object)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// pruneRendered deletes every object this gateway's earlier renders made that the latest does not.
func (r *MCPGatewayReconciler) pruneRendered(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, keep map[string]bool) error {
	var errs []error
	for _, gvk := range r.ToolAuthz.Renderer.Kinds() {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.List(ctx, list, client.MatchingLabels(authzLabels(gw))); err != nil {
			if meta.IsNoMatchError(err) {
				continue
			}
			errs = append(errs, err)
			continue
		}
		errs = append(errs, r.deleteUnrendered(ctx, gw, gvk, list.Items, keep))
	}
	return errors.Join(errs...)
}

// deleteUnrendered deletes those of one kind's objects that the latest render does not hold.
func (r *MCPGatewayReconciler) deleteUnrendered(ctx context.Context, gw *kubemootv1alpha1.MCPGateway,
	gvk schema.GroupVersionKind, items []unstructured.Unstructured, keep map[string]bool) error {
	var errs []error
	for i := range items {
		item := &items[i]
		// The gateway's caller list carries the same labels and is not rendered: it stays.
		if keep[renderedKey(gvk, item.GetName())] || (gvk.Kind == "ConfigMap" && item.GetName() == callersConfigMapName(gw)) {
			continue
		}
		if err := r.Delete(ctx, item); client.IgnoreNotFound(err) != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// removeToolAuthz deletes everything the gateway's authorization rendered, on the gateway's deletion. The
// namespaced objects would follow by owner reference; the cluster-scoped binding would not.
func (r *MCPGatewayReconciler) removeToolAuthz(ctx context.Context, gw *kubemootv1alpha1.MCPGateway) error {
	if !r.ToolAuthz.Enabled() {
		return nil
	}
	if err := r.pruneRendered(ctx, gw, map[string]bool{}); err != nil {
		logf.FromContext(ctx).Error(err, "Removing the tool authorization objects failed", "gateway", gw.Name)
		return err
	}
	return nil
}

// accountAddedOrRemoved lets a ServiceAccount event through only when an account appears or goes, which is
// what changes who may call; a changed secret list or label of an account does not.
func accountAddedOrRemoved() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return true },
		DeleteFunc: func(event.DeleteEvent) bool { return true },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
		},
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}
