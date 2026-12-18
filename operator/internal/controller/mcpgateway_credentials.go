/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// callerCredentialPayload is the part of a server's registration that makes the gateway use
// the asking person's token. A server in mode Off sends nothing, so its registration is what
// it was, unless it sets relayContext: then only the mode and relayContext go, so the gateway
// forwards the two ids and no credential.
func callerCredentialPayload(mcp *kubemootv1alpha1.MCPServer) map[string]interface{} {
	if !takesPersonsToken(mcp) {
		return relayOnlyPayload(mcp)
	}
	cc := mcp.Spec.Registry.CallerCredential
	payload := map[string]interface{}{
		"mode":         string(cc.Mode),
		"relayContext": cc.RelayContext,
	}
	if cc.Account != "" {
		payload["account"] = cc.Account
	} else {
		payload["verifier"] = cc.Verifier
	}
	if cc.LeaseURL != "" {
		payload["leaseUrl"] = cc.LeaseURL
	}
	if cc.AccountName != "" {
		payload["accountName"] = cc.AccountName
	}
	if len(cc.OnForbidden) > 0 {
		payload["onForbidden"] = cc.OnForbidden
	}
	if len(cc.ToolRequirements) > 0 {
		payload["toolRequirements"] = toolRequirementsPayload(cc.ToolRequirements)
	}
	return payload
}

// toolRequirementsPayload is each tool's required scopes, in the order declared.
func toolRequirementsPayload(requirements []kubemootv1alpha1.ToolRequirement) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(requirements))
	for _, r := range requirements {
		out = append(out, map[string]interface{}{"tool": r.Tool, "scopes": r.Scopes})
	}
	return out
}

// relayOnlyPayload is the registration of a mode Off server that relays the two ids, else nil.
func relayOnlyPayload(mcp *kubemootv1alpha1.MCPServer) map[string]interface{} {
	if mcp.Spec.Registry == nil || mcp.Spec.Registry.CallerCredential == nil ||
		!mcp.Spec.Registry.CallerCredential.RelayContext {
		return nil
	}
	return map[string]interface{}{"mode": string(kubemootv1alpha1.CallerCredentialOff), "relayContext": true}
}

// anyCallerCredentialRequired reports whether any of the servers takes the person's own token.
func anyCallerCredentialRequired(servers []kubemootv1alpha1.MCPServer) bool {
	for i := range servers {
		if takesPersonsToken(&servers[i]) {
			return true
		}
	}
	return false
}

// applyCredentialBroker lets a tool gateway lease people's tokens when a server it fronts is in
// mode Required: it runs as its own ServiceAccount, which the crew's gateway names as the one
// allowed to lease, carries a projected token for the broker's audience, and is told the
// address of the broker, the lease port of the namespace's one crew that keeps tokens. Without
// such a server, or on a gateway that is not Kubemoot's, nothing changes and an account left
// from before is removed.
func (r *MCPGatewayReconciler) applyCredentialBroker(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway, d *appsv1.Deployment) error {
	if !isKubemootGateway(gateway) {
		return nil
	}
	servers, err := r.selectedServers(ctx, gateway)
	if err != nil {
		return err
	}
	if !anyCallerCredentialRequired(servers) {
		return r.removeBrokerAccount(ctx, gateway)
	}
	if err := r.ensureBrokerAccount(ctx, gateway); err != nil {
		return err
	}
	brokerURL, err := r.tokenCrewBrokerURL(ctx, gateway.Namespace)
	if err != nil {
		return err
	}
	podSpec := &d.Spec.Template.Spec
	podSpec.ServiceAccountName = credentialBrokerAccountName(gateway.Name)
	podSpec.Volumes = append(podSpec.Volumes, brokerTokenVolume())
	c := &podSpec.Containers[0]
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{
		Name: credentialBrokerVolume, MountPath: credentialBrokerMountDir, ReadOnly: true,
	})
	if brokerURL != "" {
		c.Env = append(c.Env, corev1.EnvVar{Name: envCredentialBroker, Value: brokerURL})
	}
	return nil
}

// brokerTokenVolume projects a ServiceAccount token for the broker's audience, and no other.
func brokerTokenVolume() corev1.Volume {
	seconds := credentialBrokerTokenSeconds
	return corev1.Volume{
		Name: credentialBrokerVolume,
		VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
			Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
				Audience: credentialBrokerAudience, ExpirationSeconds: &seconds, Path: credentialBrokerTokenFile,
			}}},
		}},
	}
}

// tokenCrewBrokerURL is the lease address of the namespace's door when the door keeps people's
// tokens or declares connected accounts, empty when it does not (or the namespace has no Moot).
func (r *MCPGatewayReconciler) tokenCrewBrokerURL(ctx context.Context, namespace string) (string, error) {
	holder, err := tokenDoor(ctx, r.Client, namespace)
	if err != nil || holder == nil {
		return "", err
	}
	return holder.brokerURL(), nil
}

// tokenDoor is the namespace's door when it leases: it keeps people's tokens or declares
// connected accounts, so it is the one a tool gateway leases from. It is nil when the namespace has
// no Moot or its door leases nothing. Only a Moot's door can lease: tokens and accounts are the
// Moot's to declare, which is why there is never more than one holder.
func tokenDoor(ctx context.Context, c client.Reader, namespace string) (*door, error) {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil || moot == nil {
		return nil, err
	}
	d := mootDoor(moot)
	if !d.leases() {
		return nil, nil
	}
	return &d, nil
}

// gatewayAccountName is the ServiceAccount a gateway's pods run as: one per gateway, named for it,
// so a crew that admits the gateway as an asker names that account and no other pod's. A gateway
// that leases tokens runs as its credential broker account instead (applyCredentialBroker).
func gatewayAccountName(gateway *kubemootv1alpha1.MCPGateway) string {
	return gateway.Name
}

// ensureGatewayAccount creates the gateway's own ServiceAccount with the Deployment. It carries no
// RBAC: what the account may do is granted by the owner of whatever it asks.
func (r *MCPGatewayReconciler) ensureGatewayAccount(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: gatewayAccountName(gateway), Namespace: gateway.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = mergeLabels(sa.Labels, map[string]string{labelManagedBy: managedByValue, labelInstance: gateway.Name})
		return controllerutil.SetControllerReference(gateway, sa, r.Scheme)
	})
	return err
}

func (r *MCPGatewayReconciler) ensureBrokerAccount(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
		Name: credentialBrokerAccountName(gateway.Name), Namespace: gateway.Namespace,
	}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = mergeLabels(sa.Labels, map[string]string{labelManagedBy: managedByValue, labelInstance: gateway.Name})
		return controllerutil.SetControllerReference(gateway, sa, r.Scheme)
	})
	return err
}

func (r *MCPGatewayReconciler) removeBrokerAccount(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) error {
	sa := &corev1.ServiceAccount{}
	key := client.ObjectKey{Name: credentialBrokerAccountName(gateway.Name), Namespace: gateway.Namespace}
	// Read first: a gateway that never used the broker costs no write.
	if err := r.Get(ctx, key, sa); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(sa, gateway) {
		return nil
	}
	if err := r.Delete(ctx, sa); err != nil && !errors.IsNotFound(err) {
		return err
	}
	return nil
}
