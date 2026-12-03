/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package netpol

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

const storeComponent = "moot-store"

// The namespace's own pods (its agents and its door) and the operator reach every pod that is not a
// tool server or tool gateway, and a Moot's store is one of those: the baseline admits them to it.
func TestBaselineAdmitsTheNamespacesPodsToTheMootStore(t *testing.T) {
	objs := Baseline(testConfig(), testNS)
	internal := asPolicy(t, objs[1])
	selector, err := metav1.LabelSelectorAsSelector(&internal.Spec.PodSelector)
	if err != nil {
		t.Fatal(err)
	}
	store := labels.Set{labelComponent: storeComponent, "app.kubernetes.io/name": storeComponent}
	if !selector.Matches(store) {
		t.Errorf("the namespace's internal policy does not select the store's pods: %s", selector)
	}
	eq(t, "peers", len(internal.Spec.Ingress[0].From) >= 2, true)
}

func TestMootStoreDestIsTheStoresPodsInTheWorkloadsNamespace(t *testing.T) {
	d := MootStoreDest(8080)
	eq(t, "same namespace", d.SameNamespace, true)
	eq(t, "labels", d.PodLabels, map[string]string{labelComponent: storeComponent})
	eq(t, "port", d.Port, int32(8080))
}
