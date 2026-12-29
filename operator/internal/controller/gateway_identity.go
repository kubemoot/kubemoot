/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_identity.go is what lets a Kubemoot gateway verify who calls it: the gateway's right to
// check a token with TokenReview, the account and token of a tool server that calls it
// (spec.callsTools), and which tool servers read the crew's workspace, whose calls name a discussion
// folder.
package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	meshcontract "github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const (
	// labelGatewayCaller marks the pods of a tool server that calls its gateway, so the gateway's
	// tool port admits them.
	labelGatewayCaller = "kubemoot.ai/gateway-caller"
	// callerAccountSuffix names the account the operator makes for a calling server that names none.
	callerAccountSuffix = "-caller"
)

// gatewayReviewRBACName is the cluster-scoped RBAC of one gateway: it may check callers' tokens and
// nothing else. Names cannot hold ':', so no two gateways share one.
func gatewayReviewRBACName(gw *kubemootv1alpha1.MCPGateway) string {
	return "kubemoot:mcp-gateway:" + gw.Namespace + ":" + gw.Name
}

// ensureGatewayReviewRBAC gives the gateway's accounts the one cluster right it needs: create
// TokenReviews. The credential broker's account is bound too, because a gateway that leases runs as it.
func (r *MCPGatewayReconciler) ensureGatewayReviewRBAC(ctx context.Context, gw *kubemootv1alpha1.MCPGateway) error {
	if !isKubemootGateway(gw) {
		return nil
	}
	name := gatewayReviewRBACName(gw)
	labels := map[string]string{labelManagedBy: managedByValue, labelInstance: gw.Name}
	role := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, role, func() error {
		role.Labels = mergeLabels(role.Labels, labels)
		role.Rules = []rbacv1.PolicyRule{{APIGroups: []string{authenticationGroup},
			Resources: []string{tokenReviewsResource}, Verbs: []string{"create"}}}
		return nil
	}); err != nil {
		return fmt.Errorf("the ClusterRole %s: %w", name, err)
	}
	binding := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, binding, func() error {
		binding.Labels = mergeLabels(binding.Labels, labels)
		binding.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: kindClusterRole, Name: name}
		binding.Subjects = []rbacv1.Subject{
			{Kind: rbacv1.ServiceAccountKind, Name: gatewayAccountName(gw), Namespace: gw.Namespace},
			{Kind: rbacv1.ServiceAccountKind, Name: credentialBrokerAccountName(gw.Name), Namespace: gw.Namespace},
		}
		return nil
	}); err != nil {
		return fmt.Errorf("the ClusterRoleBinding %s: %w", name, err)
	}
	return nil
}

// removeGatewayReviewRBAC deletes the gateway's cluster-scoped RBAC, which no owner reference reaches.
func (r *MCPGatewayReconciler) removeGatewayReviewRBAC(ctx context.Context, gw *kubemootv1alpha1.MCPGateway) error {
	if !isKubemootGateway(gw) {
		return nil
	}
	meta := metav1.ObjectMeta{Name: gatewayReviewRBACName(gw)}
	for _, obj := range []client.Object{&rbacv1.ClusterRoleBinding{ObjectMeta: meta}, &rbacv1.ClusterRole{ObjectMeta: meta}} {
		if err := r.Delete(ctx, obj); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("removing %s: %w", meta.Name, err)
		}
	}
	return nil
}

// callsGateway reports whether the server's pods call their gateway: it names tools and it has pods.
func callsGateway(s *kubemootv1alpha1.MCPServer) bool {
	return len(s.Spec.CallsTools) > 0 && s.Spec.ExternalEndpoint == ""
}

// serverCallerAccount is the account a calling server's pods run as: the one it names, else its own.
func serverCallerAccount(s *kubemootv1alpha1.MCPServer) string {
	if s.Spec.ServiceAccountName != "" {
		return s.Spec.ServiceAccountName
	}
	return boundedName(s.Name + callerAccountSuffix)
}

// ensureCallerAccount makes the account of a calling server that names none. It carries no
// Kubernetes rights and its pods mount only the token for the gateway.
func (r *MCPServerReconciler) ensureCallerAccount(ctx context.Context, s *kubemootv1alpha1.MCPServer) error {
	if !callsGateway(s) || s.Spec.ServiceAccountName != "" {
		return nil
	}
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: serverCallerAccount(s), Namespace: s.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = mergeLabels(sa.Labels, map[string]string{labelManagedBy: managedByValue})
		sa.AutomountServiceAccountToken = boolPtr(false)
		return controllerutil.SetControllerReference(s, sa, r.Scheme)
	})
	return err
}

// applyGatewayCaller gives a calling server's containers the token they present to the gateway, and
// labels its pods so the gateway's tool port admits them.
func applyGatewayCaller(s *kubemootv1alpha1.MCPServer, d *appsv1.Deployment) {
	if !callsGateway(s) {
		return
	}
	labels := maps.Clone(d.Spec.Template.Labels)
	labels[labelGatewayCaller] = valueTrue
	d.Spec.Template.Labels = labels

	spec := &d.Spec.Template.Spec
	if s.Spec.ServiceAccountName == "" {
		spec.ServiceAccountName = serverCallerAccount(s)
		spec.AutomountServiceAccountToken = boolPtr(false)
	}
	volume, mount := toolGatewayTokenWiring()
	spec.Volumes = append(spec.Volumes, volume)
	names := natsContainersOf(s, spec)
	for i := range spec.Containers {
		c := &spec.Containers[i]
		if !slices.Contains(names, c.Name) {
			continue
		}
		c.VolumeMounts = append(slices.Clone(c.VolumeMounts), mount)
		c.Env = append(slices.Clone(c.Env), corev1.EnvVar{Name: envToolGatewayTokenFile, Value: toolGatewayTokenFile})
	}
}

// callsNameAFolder reports whether a call of the server's tools must name its discussion folder: the
// server reads or writes the crew's workspace or runs programs against it, as it declares with the
// workspace access image or a workspace NATS profile.
func callsNameAFolder(s *kubemootv1alpha1.MCPServer) bool {
	if isWorkspaceAccessImage(s.Spec.KubemootImage) {
		return true
	}
	profile := s.Annotations[AnnotationNATSConnection]
	if profile == "" {
		profile = impliedNATSProfile(s)
	}
	return profile == valueTrue || profile == meshcontract.ComponentWorkspace ||
		profile == meshcontract.ComponentMaterializer
}
