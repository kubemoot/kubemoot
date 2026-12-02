/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// A door whose askers rule is connectedAccount admits a person only while they hold a live
// connection, which the liaison keeps. The door asks the liaison's account broker, and
// proves who it is with a projected ServiceAccount token made for that broker alone.
const (
	// AccountBrokerURLEnv is the operator's setting: the base address of the liaison's account
	// broker. Empty means the install keeps no connected accounts and no gateway is given one.
	AccountBrokerURLEnv = "KUBEMOOT_ACCOUNT_BROKER_URL"

	accountBrokerVolume    = "account-broker"
	accountBrokerMountDir  = "/var/run/secrets/kubemoot/account-broker"
	accountBrokerTokenFile = "token"
	// accountBrokerTokenSeconds is the lifetime of the projected token; the kubelet rotates it
	// and the gateway reads the file on every check.
	accountBrokerTokenSeconds = int64(3600)
)

// usesConnectedAccount reports whether the door's rule is connectedAccount and can be applied.
func usesConnectedAccount(d door) bool {
	access := d.access()
	return access.Askers != nil && access.Askers.ConnectedAccount != "" &&
		len(access.TrustedHops) > 0 && validateTrustedHops(d.accounts(), access) == nil
}

// gatewayAccountBrokerEnv is the broker's address and the token file for a door that asks the
// broker: one whose askers rule is connectedAccount, or one that leases a declared account's
// token. An https broker comes with the CA file that verifies it. Nothing when the install has
// no broker or the door needs none.
func gatewayAccountBrokerEnv(d door, brokerURL, caFile string) []corev1.EnvVar {
	brokerURL = strings.TrimSpace(brokerURL)
	if brokerURL == "" || (!usesConnectedAccount(d) && !d.leasesAccounts()) {
		return nil
	}
	env := []corev1.EnvVar{
		{Name: identity.EnvAccountBrokerURL, Value: brokerURL},
		{Name: identity.EnvAccountBrokerTokenFile, Value: accountBrokerMountDir + "/" + accountBrokerTokenFile},
	}
	if caFile != "" && strings.HasPrefix(strings.ToLower(brokerURL), "https://") {
		env = append(env, corev1.EnvVar{Name: identity.EnvAccountBrokerCAFile, Value: caFile})
	}
	return env
}

// applyAccountBroker projects the broker-audience token into the gateway's pod and mounts it
// read-only into the gateway container. It changes nothing for a door that needs no broker.
// caFile is the CA file in the pod that verifies an https broker.
func applyAccountBroker(podSpec *corev1.PodSpec, d door, brokerURL, caFile string) {
	env := gatewayAccountBrokerEnv(d, brokerURL, caFile)
	if len(env) == 0 || len(podSpec.Containers) == 0 {
		return
	}
	seconds := accountBrokerTokenSeconds
	podSpec.Volumes = append(podSpec.Volumes, corev1.Volume{
		Name: accountBrokerVolume,
		VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
			Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
				Audience: identity.AccountBrokerAudience, ExpirationSeconds: &seconds, Path: accountBrokerTokenFile,
			}}},
		}},
	})
	c := &podSpec.Containers[0]
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{
		Name: accountBrokerVolume, MountPath: accountBrokerMountDir, ReadOnly: true,
	})
	c.Env = append(c.Env, env...)
}
