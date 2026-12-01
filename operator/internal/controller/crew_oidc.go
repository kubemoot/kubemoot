/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"encoding/json"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const reasonOIDC = "OIDC"

// gatewayOIDCEnv is the environment of the OIDC verifier: the issuer, the crew the people it
// names are admitted for, and the install's hash key from the Secret the crew names. The crew
// and the key are left out when the crew's service tokens already set them, so each variable is
// declared once. Nothing for a crew with no oidc.
func gatewayOIDCEnv(crew *kubemootv1alpha1.Crew, access *kubemootv1alpha1.DiscussionAccess) []corev1.EnvVar {
	if access == nil || access.OIDC == nil {
		return nil
	}
	o := access.OIDC
	raw, err := json.Marshal(identity.OIDCConfig{
		IssuerURL: o.IssuerURL, Audience: o.Audience, UsernameClaim: o.UsernameClaim,
		GroupsClaim: o.GroupsClaim, CABundle: o.CABundle,
	})
	if err != nil { // strings always marshal
		return nil
	}
	env := []corev1.EnvVar{{Name: identity.EnvOIDC, Value: string(raw)}}
	if len(access.ServiceTokens) > 0 {
		return env
	}
	env = append(env, corev1.EnvVar{Name: identity.EnvCrew, Value: identity.CrewRef{Namespace: crew.Namespace, Name: crew.Name}.String()})
	if name, key, ok := hashKeySecret(access); ok && !askersSetHashKey(access) {
		env = append(env, secretEnv(identity.EnvHashKey, name, key))
	}
	return env
}

// askersSetHashKey reports whether gatewayAskersKeyEnv already hands the gateway the hash key.
func askersSetHashKey(access *kubemootv1alpha1.DiscussionAccess) bool {
	return len(access.TrustedHops) > 0 && access.Askers != nil && access.Askers.KubernetesRBAC == nil
}

// oidcAuthentication is the Authentication condition of a crew that verifies people's ID
// tokens, and false when it declares no issuer.
func oidcAuthentication(crew *kubemootv1alpha1.Crew, access *kubemootv1alpha1.DiscussionAccess) bool {
	if access == nil || access.OIDC == nil {
		return false
	}
	msg := "A person's ID token from " + access.OIDC.IssuerURL + " is verified by use, and conversations belong to that person."
	if access.TokenReviewEnabled() {
		msg += msgAlsoKubernetes
	}
	if access.AnonymousAllowed() {
		msg += msgAlsoAnonymous
	}
	setCrewCondition(crew, conditionTypeAuthentication, metav1.ConditionTrue, reasonOIDC, msg)
	return true
}
