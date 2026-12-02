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

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

const (
	wiringNS  = "moot-a"
	wiringURL = "http://store"
)

func TestStoreServesOnlyTheNamespaceItServes(t *testing.T) {
	ep := fakeEndpoint{wiringNS, wiringURL}
	if !storeServes(ep, wiringNS) {
		t.Error("the store serves its own namespace")
	}
	if storeServes(ep, otherMootNS) {
		t.Error("a store serves one Moot, not another's namespace")
	}
	if storeServes(nil, wiringNS) {
		t.Error("no store serves nothing")
	}
}

func TestStoreTokenWiringMatchesTheFileTheClientsRead(t *testing.T) {
	volume, mount := storeTokenWiring()
	src := volume.Projected.Sources[0].ServiceAccountToken
	if src.Audience != mootstore.Audience || mount.Name != volume.Name || !mount.ReadOnly {
		t.Fatalf("wiring: %+v %+v", src, mount)
	}
	if mount.MountPath+"/"+src.Path != mootstore.PodTokenFile {
		t.Fatalf("the token lands at %s/%s, the clients read %s", mount.MountPath, src.Path, mootstore.PodTokenFile)
	}
}

func TestApplyMootStoreWiresOnlyAMootsDoor(t *testing.T) {
	ep := fakeEndpoint{wiringNS, wiringURL}
	moot := door{namespace: wiringNS, moot: &kubemootv1alpha1.Moot{}}
	cases := map[string]struct {
		d     door
		ep    StoreEndpoint
		spec  corev1.PodSpec
		wired bool
	}{
		"a Moot's door":            {moot, ep, corev1.PodSpec{Containers: []corev1.Container{{}}}, true},
		"a crew's own door":        {door{namespace: wiringNS, crew: &kubemootv1alpha1.Crew{}}, ep, corev1.PodSpec{Containers: []corev1.Container{{}}}, false},
		"another namespace":        {door{namespace: otherMootNS, moot: &kubemootv1alpha1.Moot{}}, ep, corev1.PodSpec{Containers: []corev1.Container{{}}}, false},
		"no endpoint":              {moot, nil, corev1.PodSpec{Containers: []corev1.Container{{}}}, false},
		"a pod with no containers": {moot, ep, corev1.PodSpec{}, false},
	}
	for name, c := range cases {
		spec := c.spec
		applyMootStore(&spec, c.d, c.ep)
		if got := len(spec.Volumes) == 1; got != c.wired {
			t.Errorf("%s: wired=%v, want %v", name, got, c.wired)
		}
		if c.wired {
			env := spec.Containers[0].Env
			if len(env) != 3 || env[0].Value != wiringURL || env[2].Value != mootstore.PodTokenFile {
				t.Errorf("%s: env %+v", name, env)
			}
		} else if len(spec.Containers) > 0 && len(spec.Containers[0].Env) != 0 {
			t.Errorf("%s: env set without a store", name)
		}
	}
}
