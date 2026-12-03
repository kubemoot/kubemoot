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
	"slices"
	"sort"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// podSecurityEnforceLabel is the Pod Security level of a namespace.
	podSecurityEnforceLabel = "pod-security.kubernetes.io/enforce"
	// podSecurityEnforceDefault is the level a Moot's namespace gets unless the Moot sets the key.
	podSecurityEnforceDefault = "baseline"
)

// ownershipLabels cannot be set through spec.namespaceMetadata: the operator alone writes them.
var ownershipLabels = map[string]bool{labelManagedBy: true, kubemootv1alpha1.MootNamespaceLabel: true}

// mergeMetadata brings one map of namespace metadata (labels or annotations) to what the Moot declares.
// hard are the Moot's own keys, always set. soft are defaults: set when the key is absent, kept in sync
// when the operator set it before, and left alone when someone else set it. A key the operator applied
// before (applied) that is no longer declared is removed; a key it never applied is never touched. It
// returns the new map, the keys the operator now holds, and whether anything changed. protected keys are
// skipped.
func mergeMetadata(current, hard, soft map[string]string, applied []string, protected map[string]bool) (map[string]string, []string, bool) {
	out := make(map[string]string, len(current))
	for k, v := range current {
		out[k] = v
	}
	now := map[string]bool{}
	for k, v := range hard {
		if !protected[k] {
			out[k], now[k] = v, true
		}
	}
	for k, v := range soft {
		if setsSoftDefault(k, current, hard, applied, protected) {
			out[k], now[k] = v, true
		}
	}
	for _, k := range applied {
		if !now[k] {
			delete(out, k)
		}
	}
	keys := make([]string, 0, len(now))
	for k := range now {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return out, keys, !equalStringMaps(current, out)
}

// setsSoftDefault reports whether a default key is set: not when the Moot declares it, not a protected key,
// and only when the key is absent or the operator set it before.
func setsSoftDefault(k string, current, hard map[string]string, applied []string, protected map[string]bool) bool {
	if _, isHard := hard[k]; isHard || protected[k] {
		return false
	}
	_, there := current[k]
	return !there || slices.Contains(applied, k)
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// syncNamespaceMetadata applies spec.namespaceMetadata (and the Pod Security default) to the namespace a
// Moot created or adopted, and records the keys it set. A namespace a default Moot only uses gets nothing
// of it: that Moot does not own the namespace's metadata.
func (r *MootReconciler) syncNamespaceMetadata(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	if !ownsMetadata(moot) {
		return nil
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: moot.Status.Namespace}, ns); err != nil {
		return client.IgnoreNotFound(err)
	}
	keys, changed := mergeNamespaceMetadata(moot, ns)
	if changed {
		if err := r.Update(ctx, ns); err != nil {
			return err
		}
	}
	moot.Status.AppliedNamespaceMetadata = keys
	return nil
}

// ownsMetadata reports whether the Moot created or adopted its namespace, and so owns its metadata.
func ownsMetadata(moot *kubemootv1alpha1.Moot) bool {
	origin := moot.Status.NamespaceOrigin
	return moot.Status.Namespace != "" &&
		(origin == kubemootv1alpha1.MootNamespaceCreated || origin == kubemootv1alpha1.MootNamespaceAdopted)
}

// mergeNamespaceMetadata brings the namespace's labels and annotations to what the Moot declares and returns
// the keys the operator now holds (nil when none) and whether the namespace changed.
func mergeNamespaceMetadata(moot *kubemootv1alpha1.Moot, ns *corev1.Namespace) (*kubemootv1alpha1.MootNamespaceMetadataKeys, bool) {
	var wantLabels, wantAnnos map[string]string
	if md := moot.Spec.NamespaceMetadata; md != nil {
		wantLabels, wantAnnos = md.Labels, md.Annotations
	}
	prev := moot.Status.AppliedNamespaceMetadata
	if prev == nil {
		prev = &kubemootv1alpha1.MootNamespaceMetadataKeys{}
	}
	labels, labelKeys, labelsChanged := mergeMetadata(ns.Labels, wantLabels,
		map[string]string{podSecurityEnforceLabel: podSecurityEnforceDefault}, prev.Labels, ownershipLabels)
	annos, annoKeys, annosChanged := mergeMetadata(ns.Annotations, wantAnnos, nil, prev.Annotations, nil)
	if labelsChanged || annosChanged {
		ns.Labels, ns.Annotations = labels, annos
		if len(annos) == 0 {
			ns.Annotations = nil
		}
	}
	if len(labelKeys) == 0 && len(annoKeys) == 0 {
		return nil, labelsChanged || annosChanged
	}
	return &kubemootv1alpha1.MootNamespaceMetadataKeys{Labels: labelKeys, Annotations: annoKeys}, labelsChanged || annosChanged
}
