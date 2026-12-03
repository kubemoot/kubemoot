/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// StoreEndpoint says where the Moot store is and which Moot it serves. The Moot store client is one.
// A pod of that Moot (an agent runtime, the discussion gateway) is given the address and a projected
// ServiceAccount token to call it with.
type StoreEndpoint interface {
	// Namespace is the Moot's namespace the store serves.
	Namespace() string
	// URL is the store's base URL.
	URL() string
}

// StoreOf finds the part of the Moot store a reconciler uses for the Moot of a namespace. Every Moot
// has a store of its own in its namespace, so the address follows from the namespace and the answer is
// never "another Moot's store". A nil StoreOf, as in a test that runs no store, finds none.
type StoreOf[T any] func(namespace string) T

// of returns the store of the namespace's Moot, or the zero value (a nil interface) when there is none.
func (s StoreOf[T]) of(namespace string) T {
	var none T
	if s == nil {
		return none
	}
	return s(namespace)
}

// MootStoreName is the name of a Moot store's Deployment, Service and ServiceAccount, in its Moot's
// namespace.
const MootStoreName = "moot-store"

// MootStorePort is the port of a Moot store's Service.
const MootStorePort = 8080

// MootStoreURL is the base URL of the store of the Moot in namespace.
func MootStoreURL(namespace string) string {
	return fmt.Sprintf("http://%s.%s.svc:%d", MootStoreName, namespace, MootStorePort)
}

const (
	// storeTokenVolume is the projected token volume of a pod that calls the store.
	storeTokenVolume = "moot-store-token"
	// storeTokenDir is where the token is mounted; the file in it is mootstore.PodTokenFile.
	storeTokenDir = "/var/run/secrets/kubemoot-moot-store"
	// storeTokenExpiry is how long a projected token lives; the kubelet renews it, and callers read
	// the file again on every request.
	storeTokenExpiry = int64(3600)
	// storeTokenPath is the token file in the projected volume.
	storeTokenPath = "token"
)

// storeTokenWiring is the volume and mount that give a pod the token it presents to the store, with
// the audience the store checks.
func storeTokenWiring() (corev1.Volume, corev1.VolumeMount) {
	expiry := storeTokenExpiry
	return corev1.Volume{
			Name: storeTokenVolume,
			VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
					Audience: mootstore.Audience, ExpirationSeconds: &expiry, Path: storeTokenPath,
				}}},
			}},
		},
		corev1.VolumeMount{Name: storeTokenVolume, MountPath: storeTokenDir, ReadOnly: true}
}

// Environment names of the discussion gateway's store client (see mootstore.FromEnv).
const (
	envStoreURL       = mootstore.EnvURL
	envStoreNamespace = mootstore.EnvNamespace
	envStoreTokenFile = mootstore.EnvTokenFile
)

// applyMootStore gives the Moot's door the store's address, the Moot it serves and a projected token to
// call it with. A nil endpoint (an install that runs no store, as in a test) gives it none.
func applyMootStore(spec *corev1.PodSpec, ep StoreEndpoint) {
	if ep == nil || len(spec.Containers) == 0 {
		return
	}
	volume, mount := storeTokenWiring()
	spec.Volumes = append(spec.Volumes, volume)
	c := &spec.Containers[0]
	c.VolumeMounts = append(c.VolumeMounts, mount)
	c.Env = append(c.Env,
		corev1.EnvVar{Name: envStoreURL, Value: ep.URL()},
		corev1.EnvVar{Name: envStoreNamespace, Value: ep.Namespace()},
		corev1.EnvVar{Name: envStoreTokenFile, Value: mootstore.PodTokenFile})
}
