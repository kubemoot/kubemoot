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
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// A person's own token reaches a tool in two hops that the operator wires, both off unless a
// Crew declares a serviceTokens verifier with passToTools: the crew's discussion gateway
// keeps the token in memory for the turn, and the crew's tool gateway leases it from the
// gateway's lease port for each call, proving who it is with a projected ServiceAccount token.
const (
	// credentialBrokerAudience is the audience of the tool gateway's projected token.
	credentialBrokerAudience = "kubemoot-credential-broker"
	// credentialBrokerMountDir and credentialBrokerTokenFile are where the tool gateway reads
	// that token; they match mcp.gateway.credential-broker.token-file.
	credentialBrokerMountDir  = "/var/run/secrets/kubemoot/credential-broker"
	credentialBrokerTokenFile = "token"
	credentialBrokerVolume    = "credential-broker"
	// credentialBrokerTokenSeconds is the lifetime of the projected token; the kubelet
	// rotates it and the gateway reads the file on every lease.
	credentialBrokerTokenSeconds = int64(3600)

	// The environment of the discussion gateway's lease listener, and of the tool gateway.
	envAccessBrokerSubject = "ACCESS_BROKER_SUBJECT"
	envInternalPort        = "INTERNAL_PORT"
	envCredentialBroker    = "CREDENTIAL_BROKER_URL"

	portNameInternal = "internal"

	defaultHashKeySecretKey = "hash-key"

	conditionTypeCallerCredentials = "CallerCredentials"
	reasonCallerCredentialsReady   = "Ready"
	reasonNoTokenPassingVerifier   = "NoVerifierPassesTokens"
	reasonUnknownVerifier          = "UnknownVerifier"
	reasonNoSingleToolGateway      = "NoSingleToolGateway"
)

// serviceTokenConfigs is the crew's verifiers in the form the gateway reads.
func serviceTokenConfigs(access *kubemootv1alpha1.DiscussionAccess) []identity.ServiceTokenConfig {
	if access == nil {
		return nil
	}
	out := make([]identity.ServiceTokenConfig, 0, len(access.ServiceTokens))
	for _, v := range access.ServiceTokens {
		out = append(out, identity.ServiceTokenConfig{
			Name: v.Name, VerifyURL: v.VerifyURL, VerifyMethod: v.VerifyMethod, SubjectClaim: v.SubjectClaim,
			Audiences: v.Audiences, MaxCacheSeconds: int(v.MaxCacheSeconds), PassToTools: v.PassToTools,
			Authorize: v.Authorize, Subjects: v.Subjects,
		})
	}
	return out
}

// gatewayServiceTokenEnv is the environment of the service token verifiers: the list, the crews
// they belong to (a subscriber is admitted for those crews alone), and the install's hash key from
// the Secret the Moot names. Nothing for a door with no verifier.
func gatewayServiceTokenEnv(d door, access *kubemootv1alpha1.DiscussionAccess) []corev1.EnvVar {
	configs := serviceTokenConfigs(access)
	if len(configs) == 0 {
		return nil
	}
	raw, err := json.Marshal(configs)
	if err != nil { // a list of strings and numbers always marshals
		return nil
	}
	env := []corev1.EnvVar{
		{Name: identity.EnvServiceTokens, Value: string(raw)},
		{Name: identity.EnvCrew, Value: d.crewRef().String()},
	}
	if name, key, ok := hashKeySecret(access); ok {
		env = append(env, corev1.EnvVar{Name: identity.EnvHashKey, ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: name}, Key: key},
		}})
	}
	return env
}

// hashKeySecret is the Secret and key that hold the crew's hash key, the one place the default
// key name is applied: the gateway reads the key from it and the operator reads the same one.
func hashKeySecret(access *kubemootv1alpha1.DiscussionAccess) (name, key string, ok bool) {
	if access == nil || access.HashKeySecretRef == nil {
		return "", "", false
	}
	ref := access.HashKeySecretRef
	key = ref.Key
	if key == "" {
		key = defaultHashKeySecretKey
	}
	return ref.Name, key, true
}

// passesTokens reports whether any verifier has the gateway keep the accepted token for tools.
func passesTokens(access *kubemootv1alpha1.DiscussionAccess) bool {
	if access == nil {
		return false
	}
	for i := range access.ServiceTokens {
		if access.ServiceTokens[i].PassToTools {
			return true
		}
	}
	return false
}

// credentialBrokerAccountName is the ServiceAccount of a tool gateway that leases tokens. It
// is the gateway's own, so the lease can name that one account and no other pod's.
func credentialBrokerAccountName(gatewayName string) string {
	return gatewayName + "-credential-broker"
}

// serviceAccountUser is the user name the API server gives a ServiceAccount's token.
func serviceAccountUser(namespace, name string) string {
	return "system:serviceaccount:" + namespace + ":" + name
}

// toolGatewayAccount is the ServiceAccount the namespace's tool gateway leases with: the one a
// single MCPGateway in the namespace gets. With none or several there is none to name.
func toolGatewayAccount(ctx context.Context, c client.Reader, namespace string) (string, error) {
	gateways := &kubemootv1alpha1.MCPGatewayList{}
	if err := c.List(ctx, gateways, client.InNamespace(namespace)); err != nil {
		return "", err
	}
	kubemootGateways := kubemootGatewaysOf(gateways.Items)
	if len(kubemootGateways) != 1 {
		return "", nil
	}
	return credentialBrokerAccountName(kubemootGateways[0].Name), nil
}

// isKubemootGateway reports whether the gateway is Kubemoot's own, the only one that leases.
func isKubemootGateway(gw *kubemootv1alpha1.MCPGateway) bool {
	impl := gw.Spec.Implementation
	return impl == "" || impl == kubemootv1alpha1.ImplementationKubemoot
}

func kubemootGatewaysOf(items []kubemootv1alpha1.MCPGateway) []*kubemootv1alpha1.MCPGateway {
	var out []*kubemootv1alpha1.MCPGateway
	for i := range items {
		if isKubemootGateway(&items[i]) {
			out = append(out, &items[i])
		}
	}
	return out
}

// gatewayFronts reports whether the gateway registers the namespace's server: the same
// selector test the gateway applies when it lists its servers.
func gatewayFronts(gw *kubemootv1alpha1.MCPGateway, s *kubemootv1alpha1.MCPServer) bool {
	return selectorMatches(gw.Spec.MCPServerSelector, s.Labels, true)
}

// applyCredentialLease makes a door that keeps tokens or declares connected accounts listen for
// leases: the pod carries the label its network policy keys on, the lease port is declared, and the
// one ServiceAccount allowed to lease is named. The subject is empty when the namespace has no
// single tool gateway, which leaves the listener off. A door with nothing to lease is untouched.
func (r doorReconciler) applyCredentialLease(ctx context.Context, d door, dep *appsv1.Deployment) error {
	if !d.leases() {
		return nil
	}
	account, err := toolGatewayAccount(ctx, r.Client, d.namespace)
	if err != nil {
		return err
	}
	dep.Spec.Template.Labels = mergeLabels(dep.Spec.Template.Labels, map[string]string{netpol.LabelCredentialLease: netpol.CredentialLeaseValue})
	c := &dep.Spec.Template.Spec.Containers[0]
	c.Ports = append(c.Ports, corev1.ContainerPort{
		Name: portNameInternal, ContainerPort: netpol.DiscussionGatewayLeasePort, Protocol: corev1.ProtocolTCP,
	})
	if account != "" {
		c.Env = append(c.Env,
			corev1.EnvVar{Name: envAccessBrokerSubject, Value: serviceAccountUser(d.namespace, account)},
			corev1.EnvVar{Name: envInternalPort, Value: strconv.Itoa(int(netpol.DiscussionGatewayLeasePort))})
	}
	return nil
}

// takesPersonsToken reports whether a server takes the asking person's own token, from a
// service token verifier or from a connected account.
func takesPersonsToken(s *kubemootv1alpha1.MCPServer) bool {
	return s.Spec.Registry != nil && s.Spec.Registry.CallerCredential != nil &&
		s.Spec.Registry.CallerCredential.Mode == kubemootv1alpha1.CallerCredentialRequired
}

// requiredCallerCredential reports whether a server takes the asking person's token from a
// crew's service token verifier: the tokens the crew's discussion gateway keeps and its tool
// gateway leases. A server that takes a connected account's token is not one; its crew's
// ConnectedAccounts condition describes it.
func requiredCallerCredential(s *kubemootv1alpha1.MCPServer) bool {
	return takesPersonsToken(s) && s.Spec.Registry.CallerCredential.Account == ""
}

// requiredCredentialServers names the namespace's servers in mode Required, sorted.
func requiredCredentialServers(ctx context.Context, c client.Reader, namespace string) ([]*kubemootv1alpha1.MCPServer, error) {
	servers := &kubemootv1alpha1.MCPServerList{}
	if err := c.List(ctx, servers, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	gateways := &kubemootv1alpha1.MCPGatewayList{}
	if err := c.List(ctx, gateways, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	toolGateways := kubemootGatewaysOf(gateways.Items)
	var out []*kubemootv1alpha1.MCPServer
	for i := range servers.Items {
		if requiredCallerCredential(&servers.Items[i]) && frontedByAny(toolGateways, &servers.Items[i]) {
			out = append(out, &servers.Items[i])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// frontedByAny reports whether a tool gateway registers the server; with no tool gateway at all
// every server counts, so the condition can say that none exists.
func frontedByAny(gateways []*kubemootv1alpha1.MCPGateway, s *kubemootv1alpha1.MCPServer) bool {
	if len(gateways) == 0 {
		return true
	}
	for _, gw := range gateways {
		if gatewayFronts(gw, s) {
			return true
		}
	}
	return false
}

// callerCredentialState judges the wiring one check at a time, most basic first.
func callerCredentialState(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot,
	required []*kubemootv1alpha1.MCPServer) (metav1.ConditionStatus, string, string, error) {
	access := discussionAccess(moot)
	if !passesTokens(access) {
		return metav1.ConditionFalse, reasonNoTokenPassingVerifier, fmt.Sprintf(
			"%s takes the asking person's own token, and no serviceTokens verifier of this Moot has passToTools, "+
				"so no call to it can carry one.", required[0].Name), nil
	}
	for _, s := range required {
		if name := s.Spec.Registry.CallerCredential.Verifier; !passesTokensFrom(access, name) {
			return metav1.ConditionFalse, reasonUnknownVerifier, fmt.Sprintf(
				"%s takes tokens from verifier %q, which is not a serviceTokens entry of this Moot with passToTools.",
				s.Name, name), nil
		}
	}
	account, err := toolGatewayAccount(ctx, c, moot.Status.Namespace)
	if err != nil {
		return "", "", "", err
	}
	if account == "" {
		return metav1.ConditionFalse, reasonNoSingleToolGateway,
			"The namespace needs exactly one MCPGateway to lease the person's token; it has none or several.", nil
	}
	return metav1.ConditionTrue, reasonCallerCredentialsReady,
		"The door keeps the asking person's token for the turn and the tool gateway may lease it for each call.", nil
}

// passesTokensFrom reports whether the named verifier passes tokens to tools.
func passesTokensFrom(access *kubemootv1alpha1.DiscussionAccess, name string) bool {
	for i := range access.ServiceTokens {
		if access.ServiceTokens[i].Name == name {
			return access.ServiceTokens[i].PassToTools
		}
	}
	return false
}

// enqueueCrewsInNamespace reconciles every Crew of the namespace of a tool server or a tool
// gateway, which can change what its crews report.
func enqueueCrewsInNamespace(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		crews := &kubemootv1alpha1.CrewList{}
		if err := cli.List(ctx, crews, client.InNamespace(obj.GetNamespace())); err != nil {
			return nil
		}
		reqs := make([]reconcile.Request, 0, len(crews.Items))
		for i := range crews.Items {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&crews.Items[i])})
		}
		return reqs
	})
}

// enqueueCrewsOfMoot reconciles every Crew of the namespace the Moot owns.
func enqueueCrewsOfMoot(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		moot, ok := obj.(*kubemootv1alpha1.Moot)
		if !ok || moot.Status.Namespace == "" {
			return nil
		}
		crews := &kubemootv1alpha1.CrewList{}
		if err := cli.List(ctx, crews, client.InNamespace(moot.Status.Namespace)); err != nil {
			return nil
		}
		reqs := make([]reconcile.Request, 0, len(crews.Items))
		for i := range crews.Items {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&crews.Items[i])})
		}
		return reqs
	})
}

// mootRulesOrNamespaceChanged passes a Moot's creation, a change to its spec, and the moment the
// operator records the namespace it owns (a Crew waiting on a fresh default Moot goes on then).
var mootRulesOrNamespaceChanged = predicate.Funcs{
	UpdateFunc: func(e event.UpdateEvent) bool {
		oldM, ok1 := e.ObjectOld.(*kubemootv1alpha1.Moot)
		newM, ok2 := e.ObjectNew.(*kubemootv1alpha1.Moot)
		return !ok1 || !ok2 || oldM.Generation != newM.Generation || oldM.Status.Namespace != newM.Status.Namespace
	},
}
