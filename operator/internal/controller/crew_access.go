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
	"strconv"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	// reasonRequired: every caller must present a verified identity (the default).
	reasonRequired = "Required"
	// reasonAnonymous: allowAnonymous is set, so anyone who can reach the gateway may ask.
	reasonAnonymous = "Anonymous"
	// reasonClosed: nothing the gateway can verify is declared and anonymous is not allowed.
	reasonClosed = "Closed"

	verbCreate = "create"
)

// mootDoorOf is the door a Moot declares, nil for a namespace with no Moot or a Moot with none.
func mootDoorOf(moot *kubemootv1alpha1.Moot) *kubemootv1alpha1.MootDoor {
	if moot == nil {
		return nil
	}
	return moot.Spec.Door
}

// discussionAccess is the access rule a door enforces, never nil. A namespace with no Moot, or a
// Moot that declares none, gets the default (identity required), decided in one place by
// MootDoor.EffectiveAccess; every reader of the access block goes through here so no copy of the
// default can drift.
func discussionAccess(moot *kubemootv1alpha1.Moot) *kubemootv1alpha1.DiscussionAccess {
	return mootDoorOf(moot).EffectiveAccess()
}

// gatewayAccessEnv is the access part of a door's environment. Every door is told to enforce, so a
// door never runs open because nothing was declared.
func gatewayAccessEnv(d door, access *kubemootv1alpha1.DiscussionAccess) []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: identity.EnvEnforce, Value: identity.EnvTrue},
		{Name: identity.EnvTokenReview, Value: strconv.FormatBool(access.TokenReviewEnabled())},
		{Name: identity.EnvAllowAnonymous, Value: strconv.FormatBool(access.AnonymousAllowed())},
	}
	if len(access.TokenAudiences) > 0 {
		env = append(env, corev1.EnvVar{Name: identity.EnvTokenAudiences, Value: strings.Join(access.TokenAudiences, ",")})
	}
	env = append(env, gatewayServiceTokenEnv(d, access)...)
	return append(env, gatewayOIDCEnv(d, access)...)
}

// exposesCaller reports whether the namespace lets its agents be told who is asking. It needs
// access: a door that verifies no one has no caller to describe.
func exposesCaller(moot *kubemootv1alpha1.Moot) bool {
	door := mootDoorOf(moot)
	return door != nil && door.Identity != nil && door.Identity.ExposeToAgents
}

// exposureEnv is the variable that turns on one side of telling agents who is asking: nothing
// unless the Moot exposes the caller, so by default no prompt changes and no person's name is on
// the bus.
func exposureEnv(name string, moot *kubemootv1alpha1.Moot) []corev1.EnvVar {
	if !exposesCaller(moot) {
		return nil
	}
	return []corev1.EnvVar{{Name: name, Value: identity.EnvTrue}}
}

// gatewayIdentityEnv makes the door stamp a label on the principal of the questions it queues.
func gatewayIdentityEnv(moot *kubemootv1alpha1.Moot) []corev1.EnvVar {
	return exposureEnv(identity.EnvExposeLabel, moot)
}

// agentIdentityEnv makes an agent put the caller in its turn context.
func agentIdentityEnv(moot *kubemootv1alpha1.Moot) []corev1.EnvVar {
	return exposureEnv(identity.EnvExposeCaller, moot)
}

// gatewayAccessRules are the rights a gateway needs to verify callers: create TokenReviews
// and SubjectAccessReviews.
func gatewayAccessRules(access *kubemootv1alpha1.DiscussionAccess) []rbacv1.PolicyRule {
	if !access.TokenReviewEnabled() {
		return append(leaseAccessRules(access), hopAccessRules(access)...)
	}
	return []rbacv1.PolicyRule{
		{APIGroups: []string{authenticationGroup}, Resources: []string{tokenReviewsResource}, Verbs: []string{verbCreate}},
		{APIGroups: []string{"authorization.k8s.io"}, Resources: []string{"subjectaccessreviews"}, Verbs: []string{verbCreate}},
	}
}

// hopAccessRules are the rights of a gateway that verifies no Kubernetes token but accepts a
// trusted hop's assertion under the kubernetesRBAC rule: it asks Kubernetes whether the
// asserted user may use the crew. No other rule calls the Kubernetes API for the asker.
func hopAccessRules(access *kubemootv1alpha1.DiscussionAccess) []rbacv1.PolicyRule {
	if len(access.TrustedHops) == 0 || access.Askers == nil || access.Askers.KubernetesRBAC == nil {
		return nil
	}
	return []rbacv1.PolicyRule{
		{APIGroups: []string{"authorization.k8s.io"}, Resources: []string{"subjectaccessreviews"}, Verbs: []string{verbCreate}},
	}
}

// leaseAccessRules are the rights of a gateway that verifies no Kubernetes token but keeps
// people's tokens: it checks the tool gateway's ServiceAccount token with a TokenReview.
func leaseAccessRules(access *kubemootv1alpha1.DiscussionAccess) []rbacv1.PolicyRule {
	if !passesTokens(access) {
		return nil
	}
	return []rbacv1.PolicyRule{
		{APIGroups: []string{authenticationGroup}, Resources: []string{tokenReviewsResource}, Verbs: []string{verbCreate}},
	}
}

// acceptedCallers names, one phrase each, the callers the gateway verifies: what it takes
// to be known. Empty means the access block names nothing the gateway can verify.
func acceptedCallers(access *kubemootv1alpha1.DiscussionAccess) []string {
	var out []string
	if access.OIDC != nil {
		out = append(out, "a person's ID token from "+access.OIDC.IssuerURL)
	}
	if len(access.ServiceTokens) > 0 {
		names := make([]string, 0, len(access.ServiceTokens))
		for _, v := range access.ServiceTokens {
			names = append(names, v.Name)
		}
		out = append(out, "a person's own token from "+strings.Join(names, ", "))
	}
	if len(access.TrustedHops) > 0 {
		names := make([]string, 0, len(access.TrustedHops))
		for _, h := range access.TrustedHops {
			names = append(names, h.Name)
		}
		out = append(out, "the assertion of who is asking from "+strings.Join(names, ", ")+" ("+askersSentence(access.Askers)+")")
	}
	if access.TokenReviewEnabled() {
		out = append(out, "a Kubernetes token (each caller needs get on the Crew it asks)")
	}
	return out
}

// warnedNoAccess holds the UIDs of the Moots already warned about, so the warning is one
// line per Moot for the life of the operator process and not one per reconcile.
var warnedNoAccess sync.Map

// warnNoAccessBlock logs one warning for a Moot whose door runs with the default because the Moot
// declares no spec.door.access: it refuses callers that present no verified identity, and the log
// says what to set.
func warnNoAccessBlock(ctx context.Context, moot *kubemootv1alpha1.Moot) {
	if moot.Spec.Door.AccessDeclared() {
		return
	}
	if _, seen := warnedNoAccess.LoadOrStore(moot.UID, struct{}{}); seen {
		return
	}
	logf.FromContext(ctx).Info("WARNING: the Moot declares no spec.door.access, so its door "+
		"refuses callers that present no verified identity; set spec.door.access.allowAnonymous: true to accept "+
		"them, or declare how callers sign in", "namespace", moot.Status.Namespace)
}

const (
	msgNoAccessBlock = " spec.door.access is not set, so this is the default: set allowAnonymous: true to accept " +
		"callers with no token, or name what the door verifies (tokenReview, oidc, serviceTokens, trustedHops)."
	msgRequired  = "Callers must present a verified identity: "
	msgAnonymous = "allowAnonymous is set: anyone who can reach the door may ask, as the anonymous caller, " +
		"and their conversations are visible to every anonymous caller."
)

// reconcileAuthentication records the Authentication condition of a Moot, which says plainly
// which callers its door accepts: True (Required) when every caller must present a verified
// identity, which is the default; False (Anonymous) only when allowAnonymous is set; False
// (Closed) when nothing the door can verify is declared and anonymous is not allowed, so it
// refuses every request. It follows what the door does, not only what the spec says.
func reconcileAuthentication(moot *kubemootv1alpha1.Moot, hosts identity.PolicyHosts) {
	access := discussionAccess(moot)
	if invalidTrustedHops(moot, access, hosts) {
		return
	}
	callers := acceptedCallers(access)
	hint := ""
	if !moot.Spec.Door.AccessDeclared() {
		hint = msgNoAccessBlock
	}
	switch {
	case access.AnonymousAllowed():
		msg := msgAnonymous
		if len(callers) > 0 {
			msg += " A caller that presents a token is still verified: " + strings.Join(callers, "; ") + "."
		}
		setMootCondition(moot, kubemootv1alpha1.MootConditionAuthentication, metav1.ConditionFalse, reasonAnonymous, msg)
	case len(callers) == 0:
		setMootCondition(moot, kubemootv1alpha1.MootConditionAuthentication, metav1.ConditionFalse, reasonClosed,
			"The door verifies no token and accepts no anonymous caller, so it refuses every request and the namespace's "+
				"crews are unreachable. Set tokenReview, oidc, serviceTokens or trustedHops, or allowAnonymous: true.")
	default:
		setMootCondition(moot, kubemootv1alpha1.MootConditionAuthentication, metav1.ConditionTrue, reasonRequired,
			msgRequired+strings.Join(callers, "; ")+". Conversations belong to their caller."+hint)
	}
}

// setMootCondition records one status condition at the Moot's current generation.
func setMootCondition(moot *kubemootv1alpha1.Moot, conditionType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&moot.Status.Conditions, metav1.Condition{
		Type: conditionType, Status: status, Reason: reason, Message: message,
		ObservedGeneration: moot.Generation, LastTransitionTime: metav1.Now(),
	})
}
