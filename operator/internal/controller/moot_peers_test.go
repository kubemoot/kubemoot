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
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"
)

func peersMoot(peers *kubemootv1alpha1.MootPeers, crews ...string) *kubemootv1alpha1.Moot {
	m := &kubemootv1alpha1.Moot{Spec: kubemootv1alpha1.MootSpec{Peers: peers}}
	for _, c := range crews {
		m.Status.Crews = append(m.Status.Crews, kubemootv1alpha1.MootCrewStatus{Name: c, Lifetime: "standing"})
	}
	return m
}

func peerCall(from string, to ...string) kubemootv1alpha1.MootPeerCall {
	c := kubemootv1alpha1.MootPeerCall{From: from}
	for _, t := range to {
		c.To = append(c.To, kubemootv1alpha1.MootPeerName(t))
	}
	return c
}

func TestPeersConditionIsTrueAndOffWithoutAPolicy(t *testing.T) {
	m := peersMoot(nil, "a")
	reportPeers(m)
	c := meta.FindStatusCondition(m.Status.Conditions, kubemootv1alpha1.MootConditionPeers)
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != kubemootv1alpha1.MootReasonPeersOff {
		t.Fatalf("%+v", c)
	}
	if m.Status.Peers == nil || m.Status.Peers.Enabled || m.Status.Peers.Pairs != 0 {
		t.Fatalf("%+v", m.Status.Peers)
	}
}

func TestPeersConditionCountsResolvedPairs(t *testing.T) {
	m := peersMoot(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{peerCall("a", "b", "c")}}, "a", "b", "c")
	reportPeers(m)
	c := meta.FindStatusCondition(m.Status.Conditions, kubemootv1alpha1.MootConditionPeers)
	if c.Status != metav1.ConditionTrue || c.Reason != kubemootv1alpha1.MootReasonCallsResolved {
		t.Fatalf("%+v", c)
	}
	if got := m.Status.Peers; got.Pairs != 2 || got.Resolved != 2 || !got.Enabled {
		t.Fatalf("%+v", got)
	}
}

// A pair that names a missing crew is a condition with the names and never an error: the Moot works.
func TestPeersConditionNamesTheCrewsThatAreMissing(t *testing.T) {
	m := peersMoot(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{
		peerCall("a", "b", "ghost"), peerCall("phantom", "a")}}, "a", "b")
	reportPeers(m)
	c := meta.FindStatusCondition(m.Status.Conditions, kubemootv1alpha1.MootConditionPeers)
	if c.Status != metav1.ConditionFalse || c.Reason != kubemootv1alpha1.MootReasonUnresolvedCalls {
		t.Fatalf("%+v", c)
	}
	if !strings.Contains(c.Message, "ghost, phantom") || m.Status.Peers.Resolved != 1 || m.Status.Peers.Pairs != 3 {
		t.Fatalf("%q %+v", c.Message, m.Status.Peers)
	}
}

func TestPeersPolicyFileIsTheEffectivePolicy(t *testing.T) {
	m := peersMoot(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{peerCall("a", "b")}})
	data, err := m.EffectivePeers().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	p, err := peerpolicy.Parse(data)
	if err != nil || !p.Allows("a", "b") || p.MaxDepth != 2 || p.MaxCallsPerThread != 4 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestDoorMountsThePeersPolicyOptionally(t *testing.T) {
	spec := &corev1.PodSpec{Containers: []corev1.Container{{Name: "door"}}}
	withPeersPolicy(spec)
	if len(spec.Volumes) != 1 || spec.Volumes[0].ConfigMap == nil || spec.Volumes[0].ConfigMap.Optional == nil || !*spec.Volumes[0].ConfigMap.Optional {
		t.Fatalf("%+v", spec.Volumes)
	}
	c := spec.Containers[0]
	if len(c.VolumeMounts) != 1 || !c.VolumeMounts[0].ReadOnly || c.Env[0].Value != "/etc/kubemoot/peers/peers.json" {
		t.Fatalf("%+v", c)
	}
}
