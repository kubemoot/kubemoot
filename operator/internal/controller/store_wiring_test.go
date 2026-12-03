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

	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

const (
	wiringNS  = "moot-a"
	wiringURL = "http://store"
)

func TestAStoreOfNoneFindsNone(t *testing.T) {
	var none StoreOf[StoreEndpoint]
	if none.of(wiringNS) != nil {
		t.Error("a nil StoreOf finds a store")
	}
	if got := fixedStore[StoreEndpoint](fakeEndpoint{wiringNS, wiringURL}).of(wiringNS); got == nil || got.URL() != wiringURL {
		t.Errorf("fixedStore found %v", got)
	}
}

func TestMootStoreURLFollowsFromTheNamespace(t *testing.T) {
	if got := MootStoreURL("team-a"); got != "http://moot-store.team-a.svc:8080" {
		t.Errorf("URL = %s", got)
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

func TestApplyMootStoreWiresTheDoorOnlyWithAStore(t *testing.T) {
	ep := fakeEndpoint{wiringNS, wiringURL}
	cases := map[string]struct {
		ep    StoreEndpoint
		spec  corev1.PodSpec
		wired bool
	}{
		"a store":                  {ep, corev1.PodSpec{Containers: []corev1.Container{{}}}, true},
		"no endpoint":              {nil, corev1.PodSpec{Containers: []corev1.Container{{}}}, false},
		"a pod with no containers": {ep, corev1.PodSpec{}, false},
	}
	for name, c := range cases {
		spec := c.spec
		applyMootStore(&spec, c.ep)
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
