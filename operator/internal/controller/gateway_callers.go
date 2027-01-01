/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_callers.go is what the Kubemoot gateway needs to tell its callers apart, in every install:
// the list of the accounts that may call it, the tools each may use and the discussion folders each may
// name, and the volume that mounts it. The gateway verifies each caller's ServiceAccount token itself
// and refuses an account the list does not hold.
package controller

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete

const (
	// envCallersFile names the file that lists the gateway's callers.
	envCallersFile = "MCP_GATEWAY_CALLERS_FILE"
	callersDir     = "/etc/kubemoot/callers"
	callersKey     = "callers.json"
	callersVolume  = "callers"
)

// gatewayBehindProxy reports whether the product's proxy stands in front of this gateway: the
// proxy's objects are applied (ToolAuthzReady is True), so the proxy's pods are admitted to the tool port.
func (r *MCPGatewayReconciler) gatewayBehindProxy(gw *kubemootv1alpha1.MCPGateway) bool {
	return toolAuthzActive(r.ToolAuthz, gw)
}

// proxySelector is the label set of the proxy pods that may call the gateway.
func (r *MCPGatewayReconciler) proxySelector(gw *kubemootv1alpha1.MCPGateway) map[string]string {
	return r.ToolAuthz.Renderer.ProxySelector(gateway.Input{Name: gw.Name, Namespace: gw.Namespace})
}

func callersConfigMapName(gw *kubemootv1alpha1.MCPGateway) string { return gw.Name + "-callers" }

// applyCallerScope gives a Kubemoot gateway the list to read. The list volume is optional: a gateway
// that starts before the list exists admits no account until it does.
func (r *MCPGatewayReconciler) applyCallerScope(gw *kubemootv1alpha1.MCPGateway, d *appsv1.Deployment) {
	if !isKubemootGateway(gw) || len(d.Spec.Template.Spec.Containers) == 0 {
		return
	}
	optional := true
	spec := &d.Spec.Template.Spec
	// The gateway checks callers' tokens with TokenReview, which needs its own.
	spec.AutomountServiceAccountToken = boolPtr(true)
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: callersVolume, VolumeSource: corev1.VolumeSource{
		ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: callersConfigMapName(gw)}, Optional: &optional},
	}})
	c := &spec.Containers[0]
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{Name: callersVolume, MountPath: callersDir, ReadOnly: true})
	c.Env = append(c.Env, corev1.EnvVar{Name: envCallersFile, Value: callersDir + "/" + callersKey})
}

// syncCallerList writes the callers of a Kubemoot gateway from the live Agents, MCPServers and
// ServiceAccounts. It is written from the same callers as the tool gateway product's rules. It returns
// the revision of what it wrote, empty for a gateway that reads no list.
func (r *MCPGatewayReconciler) syncCallerList(ctx context.Context, gw *kubemootv1alpha1.MCPGateway,
	servers []kubemootv1alpha1.MCPServer) (string, error) {
	if !isKubemootGateway(gw) {
		return "", nil
	}
	fronted := authzServers(servers)
	callers, err := r.authzCallers(ctx, gw.Namespace, servers, fronted)
	if err != nil {
		return "", fmt.Errorf("finding the gateway's callers: %w", err)
	}
	return r.applyCallerList(ctx, gw, gateway.Input{Servers: fronted, Callers: callers})
}

// applyCallerList writes the list of callers and their tools the gateway reads. It is written from the
// same input as the product's rules, so the two cannot disagree. It returns the list's revision.
func (r *MCPGatewayReconciler) applyCallerList(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, in gateway.Input) (string, error) {
	body, err := gateway.CallerListJSON(in)
	if err != nil {
		return "", err
	}
	return callerListRevision(body), r.writeCallerList(ctx, gw, body)
}

// writeCallerList puts the list in the ConfigMap the gateway mounts, creating or updating it.
func (r *MCPGatewayReconciler) writeCallerList(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, body []byte) error {
	want := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: callersConfigMapName(gw), Namespace: gw.Namespace, Labels: authzLabels(gw)},
		Data:       map[string]string{callersKey: string(body)},
	}
	if err := controllerutil.SetControllerReference(gw, want, r.Scheme); err != nil {
		return err
	}
	have := &corev1.ConfigMap{}
	err := r.Get(ctx, client.ObjectKeyFromObject(want), have)
	switch {
	case apierrors.IsNotFound(err):
		return r.Create(ctx, want)
	case err != nil:
		return fmt.Errorf("reading the list of callers: %w", err)
	case have.Data[callersKey] == string(body):
		return nil
	}
	have.Data = want.Data
	return r.Update(ctx, have)
}
