/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_callers.go is what the Kubemoot gateway needs to sit behind the tool gateway product: the
// network rule that makes the proxy its only client, the header it trusts for who is calling, and the
// list of tools each caller may use, which its search and load tools show instead of every tool. The
// product still decides every call; the list only keeps the agent from being offered a tool it
// would be refused.
package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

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
	// envCallersHeader and envCallersFile switch the gateway's caller scope on: the request header
	// that names the caller, and the file that lists each caller's tools.
	envCallersHeader = "MCP_GATEWAY_CALLERS_HEADER"
	envCallersFile   = "MCP_GATEWAY_CALLERS_FILE"
	callersDir       = "/etc/kubemoot/callers"
	callersKey       = "callers.json"
	callersVolume    = "callers"
)

// gatewayBehindProxy reports whether the product's proxy stands in front of this gateway.
func (r *MCPGatewayReconciler) gatewayBehindProxy(gw *kubemootv1alpha1.MCPGateway) bool {
	return r.ToolAuthz.Enabled() && isKubemootGateway(gw)
}

// proxySelector is the label set of the proxy pods that may call the gateway.
func (r *MCPGatewayReconciler) proxySelector(gw *kubemootv1alpha1.MCPGateway) map[string]string {
	return r.ToolAuthz.Renderer.ProxySelector(gateway.Input{Name: gw.Name, Namespace: gw.Namespace})
}

func callersConfigMapName(gw *kubemootv1alpha1.MCPGateway) string { return gw.Name + "-callers" }

// applyCallerScope gives the gateway the header to trust and the list to read. The list volume is
// optional: a gateway that starts before the list exists lists nothing to any caller until it does.
func (r *MCPGatewayReconciler) applyCallerScope(gw *kubemootv1alpha1.MCPGateway, d *appsv1.Deployment) {
	if !r.gatewayBehindProxy(gw) || len(d.Spec.Template.Spec.Containers) == 0 {
		return
	}
	optional := true
	spec := &d.Spec.Template.Spec
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: callersVolume, VolumeSource: corev1.VolumeSource{
		ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: callersConfigMapName(gw)}, Optional: &optional},
	}})
	c := &spec.Containers[0]
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{Name: callersVolume, MountPath: callersDir, ReadOnly: true})
	c.Env = append(c.Env,
		corev1.EnvVar{Name: envCallersHeader, Value: gateway.CallerHeader},
		corev1.EnvVar{Name: envCallersFile, Value: callersDir + "/" + callersKey})
}

// callerList is the file the gateway reads: for each caller's subject, the tools it may use.
type callerList struct {
	Callers map[string][]callerTool `json:"callers"`
}

type callerTool struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
}

func buildCallerList(in gateway.Input) ([]byte, error) {
	list := callerList{Callers: map[string][]callerTool{}}
	for _, c := range in.Callers {
		tools := []callerTool{}
		for _, ref := range gateway.Allowed(in.Servers, c) {
			tools = append(tools, callerTool{Server: ref.Server, Tool: ref.Tool})
		}
		sort.Slice(tools, func(i, j int) bool {
			return tools[i].Server+"/"+tools[i].Tool < tools[j].Server+"/"+tools[j].Tool
		})
		list.Callers[c.Subject()] = tools
	}
	return json.Marshal(list)
}

// applyCallerList writes the list of callers and their tools the gateway reads. It is written from the
// same input as the product's rules, so the two cannot disagree.
func (r *MCPGatewayReconciler) applyCallerList(ctx context.Context, gw *kubemootv1alpha1.MCPGateway, in gateway.Input) error {
	body, err := buildCallerList(in)
	if err != nil {
		return err
	}
	want := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: callersConfigMapName(gw), Namespace: gw.Namespace, Labels: authzLabels(gw)},
		Data:       map[string]string{callersKey: string(body)},
	}
	if err := controllerutil.SetControllerReference(gw, want, r.Scheme); err != nil {
		return err
	}
	have := &corev1.ConfigMap{}
	err = r.Get(ctx, client.ObjectKeyFromObject(want), have)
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
