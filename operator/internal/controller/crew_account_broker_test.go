/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	brokerURL               = "http://liaison.kubemoot.svc:8081"
	accountGatewayContainer = "gateway"
)

// connectedAccountMoot is a Moot whose rule is connectedAccount and which declares the account.
func connectedAccountMoot(t *testing.T) *kubemootv1alpha1.Moot {
	t.Helper()
	moot := crewWithHops(hopAccess(validHopKey(t), &kubemootv1alpha1.AskerRule{ConnectedAccount: celAccount}))
	moot.Spec.Door.ConnectedAccounts = []kubemootv1alpha1.ConnectedAccount{{Name: celAccount}}
	return moot
}

func connectedAccountDoor(t *testing.T) door { return mootDoor(connectedAccountMoot(t)) }

func gatewayPod() *corev1.PodSpec {
	return &corev1.PodSpec{Containers: []corev1.Container{{Name: accountGatewayContainer}}}
}

func TestAConnectedAccountDoorGetsTheBrokerAndAScopedToken(t *testing.T) {
	d := connectedAccountDoor(t)
	pod := gatewayPod()
	applyAccountBroker(pod, d, brokerURL, "")
	env := pod.Containers[0].Env
	if v, _ := envValue(env, identity.EnvAccountBrokerURL); v != brokerURL {
		t.Errorf("broker address: %q", v)
	}
	if v, _ := envValue(env, identity.EnvAccountBrokerTokenFile); v != accountBrokerMountDir+"/token" {
		t.Errorf("token file: %q", v)
	}
	if len(pod.Volumes) != 1 || pod.Volumes[0].Projected == nil {
		t.Fatalf("volumes: %+v", pod.Volumes)
	}
	src := pod.Volumes[0].Projected.Sources
	if len(src) != 1 || src[0].ServiceAccountToken.Audience != identity.AccountBrokerAudience {
		t.Fatalf("the projected token must be for the broker alone: %+v", src)
	}
	if m := pod.Containers[0].VolumeMounts; len(m) != 1 || !m[0].ReadOnly || m[0].MountPath != accountBrokerMountDir {
		t.Errorf("mount: %+v", m)
	}
}

func TestOtherDoorsAndInstallsWithoutABrokerGetNothing(t *testing.T) {
	other := mootDoor(crewWithHops(hopAccess(validHopKey(t), anySignedIn)))
	cases := map[string]struct {
		door door
		url  string
	}{
		"another rule kind":   {other, brokerURL},
		"no broker installed": {connectedAccountDoor(t), ""},
		"blank address":       {connectedAccountDoor(t), "  "},
		"a door with no hops": {mootDoor(crewWithAccess(nil)), brokerURL},
	}
	for name, c := range cases {
		pod := gatewayPod()
		applyAccountBroker(pod, c.door, c.url, "")
		if len(pod.Volumes) != 0 || len(pod.Containers[0].Env) != 0 || len(pod.Containers[0].VolumeMounts) != 0 {
			t.Errorf("%s: the pod was changed: %+v", name, pod)
		}
	}
	applyAccountBroker(&corev1.PodSpec{}, connectedAccountDoor(t), brokerURL, "") // no container: no panic
}

func TestAConnectedAccountDoorWhoseHopsCannotBeAppliedGetsNoBroker(t *testing.T) {
	moot := connectedAccountMoot(t)
	moot.Spec.Door.ConnectedAccounts = nil // the rule names an account the Moot does not declare
	if usesConnectedAccount(mootDoor(moot)) {
		t.Fatal("an invalid rule must not be applied")
	}
}

func accountLeasingMoot(t *testing.T) *kubemootv1alpha1.Moot {
	t.Helper()
	moot := crewWithAccess(nil)
	moot.Spec.Door.ConnectedAccounts = []kubemootv1alpha1.ConnectedAccount{{Name: celAccount}}
	return moot
}

func TestAMootThatDeclaresAnAccountLeasesItsToken(t *testing.T) {
	d := mootDoor(accountLeasingMoot(t))
	if usesConnectedAccount(d) || !d.leasesAccounts() || !d.leases() || d.keepsTokens() {
		t.Fatal("a Moot with an account and no connectedAccount rule leases, and keeps no tokens")
	}
	pod := gatewayPod()
	applyAccountBroker(pod, d, brokerURL, "")
	env := pod.Containers[0].Env
	if v, _ := envValue(env, identity.EnvAccountBrokerURL); v != brokerURL {
		t.Errorf("broker address: %q", v)
	}
	if len(pod.Volumes) != 1 || pod.Volumes[0].Projected.Sources[0].ServiceAccountToken.Audience != identity.AccountBrokerAudience {
		t.Errorf("the token must be for the broker alone: %+v", pod.Volumes)
	}
}

func TestADoorWithNothingToLeaseLeasesNothing(t *testing.T) {
	none := mootDoor(crewWithAccess(nil))
	crewOwn := crewDoor(&kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "c", Namespace: "ns"}})
	for name, d := range map[string]door{"no accounts": none, "a crew's own door": crewOwn} {
		if d.leases() {
			t.Errorf("%s: leases", name)
		}
		pod := gatewayPod()
		applyAccountBroker(pod, d, brokerURL, "")
		if len(pod.Volumes) != 0 || len(pod.Containers[0].Env) != 0 {
			t.Errorf("%s: the pod was changed: %+v", name, pod)
		}
	}
}
