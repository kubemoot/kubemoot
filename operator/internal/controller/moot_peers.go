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
	"fmt"
	"slices"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"
)

const (
	// mootPeersConfigMapName holds the policy for crews calling crews, where the door reads it. A mounted
	// ConfigMap is read again by the kubelet, so a policy edit reaches the running door without a restart
	// and stops no call in flight.
	mootPeersConfigMapName = "moot-door-peers"
	// mootPeersVolume and mootPeersMountPath are where the door's pod mounts it.
	mootPeersVolume    = "peers-policy"
	mootPeersMountPath = "/etc/kubemoot/peers"
)

// reportPeers sets status.peers and the Peers condition from spec.peers and the namespace's crews. It only
// reports: a pair that names a crew the Moot does not hold is a condition, never an error, and nothing
// here stops a call.
func reportPeers(moot *kubemootv1alpha1.Moot) {
	policy := moot.EffectivePeers()
	held := map[string]bool{}
	for _, c := range moot.Status.Crews {
		held[c.Name] = true
	}
	resolved, missing := resolvePairs(policy, held)
	moot.Status.Peers = &kubemootv1alpha1.MootPeersStatus{Enabled: policy.Enabled, Pairs: policy.Pairs(), Resolved: resolved}
	switch {
	case !policy.Enabled:
		setMootCondition(moot, kubemootv1alpha1.MootConditionPeers, metav1.ConditionTrue, kubemootv1alpha1.MootReasonPeersOff,
			"Crews do not call other crews: spec.peers does not enable it")
	case len(missing) > 0:
		setMootCondition(moot, kubemootv1alpha1.MootConditionPeers, metav1.ConditionFalse, kubemootv1alpha1.MootReasonUnresolvedCalls,
			fmt.Sprintf("%d of %d listed pairs name a crew the Moot does not hold: %s; the door refuses a call to or from it",
				len(missing), policy.Pairs(), strings.Join(missing, ", ")))
	default:
		setMootCondition(moot, kubemootv1alpha1.MootConditionPeers, metav1.ConditionTrue, kubemootv1alpha1.MootReasonCallsResolved,
			fmt.Sprintf("%d listed pairs, every one naming crews the Moot holds", policy.Pairs()))
	}
}

// resolvePairs counts the listed pairs whose two crews exist, and names the crews that do not.
func resolvePairs(policy peerpolicy.Policy, held map[string]bool) (resolved int32, missing []string) {
	for from, tos := range policy.Calls {
		for _, to := range tos {
			if held[from] && held[to] {
				resolved++
			}
			for _, name := range []string{from, to} {
				if !held[name] && !slices.Contains(missing, name) {
					missing = append(missing, name)
				}
			}
		}
	}
	sort.Strings(missing)
	return resolved, missing
}

// reconcilePeersPolicy writes the policy the door reads. It is written whether or not peers are on, so a
// door that finds no file can only mean the operator has not run yet, and refuses every call.
func (r doorReconciler) reconcilePeersPolicy(ctx context.Context, d door) error {
	data, err := d.moot.EffectivePeers().Marshal()
	if err != nil {
		return err
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: mootPeersConfigMapName, Namespace: d.namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		cm.Labels = d.labels()
		cm.Data = map[string]string{peerpolicy.FileName: string(data)}
		return controllerutil.SetControllerReference(d.owner, cm, r.Scheme)
	})
	return err
}

// withPeersPolicy mounts the policy ConfigMap into the door's pod. The mount is optional: a door that
// starts before the ConfigMap exists runs, and refuses every peer call until the file appears.
func withPeersPolicy(spec *corev1.PodSpec) {
	optional := true
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: mootPeersVolume, VolumeSource: corev1.VolumeSource{
		ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: mootPeersConfigMapName}, Optional: &optional},
	}})
	for i := range spec.Containers {
		spec.Containers[i].VolumeMounts = append(spec.Containers[i].VolumeMounts,
			corev1.VolumeMount{Name: mootPeersVolume, MountPath: mootPeersMountPath, ReadOnly: true})
		spec.Containers[i].Env = append(spec.Containers[i].Env,
			corev1.EnvVar{Name: "PEERS_POLICY_FILE", Value: mootPeersMountPath + "/" + peerpolicy.FileName})
	}
}
