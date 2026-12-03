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
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	// personKeySecretName is the Secret in a Moot's namespace that holds the key its door signs
	// person assertions with. It is the Moot's, owned by it, and goes with it.
	personKeySecretName = "kubemoot-person-key"
	personKeyPrivate    = "private.pem"
	personKeyPublic     = "public.pem"
	personKeyVolume     = "person-key"
	personKeyMountDir   = "/etc/kubemoot/person-key"
)

// reconcilePersonKey makes the Moot's person assertion key and publishes its public half. The
// private half stays in the Secret the door mounts; the public half goes to a ConfigMap in the Moot's
// namespace, which the Moot's store mounts. An existing key is kept, so a door that
// is running keeps signing what the store keeps accepting; one that cannot be read is replaced.
func (r doorReconciler) reconcilePersonKey(ctx context.Context, d door) error {
	public, err := r.ensurePersonKeySecret(ctx, d)
	if err != nil {
		return fmt.Errorf("person assertion key: %w", err)
	}
	return r.publishPersonKey(ctx, d, public)
}

func (r doorReconciler) ensurePersonKeySecret(ctx context.Context, d door) (string, error) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: personKeySecretName, Namespace: d.namespace}}
	var public string
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		pub, err := identity.PublicKeyOf(string(secret.Data[personKeyPrivate]))
		if err != nil {
			priv, generated, genErr := identity.PersonKeyPair()
			if genErr != nil {
				return genErr
			}
			secret.Data = map[string][]byte{personKeyPrivate: []byte(priv)}
			pub = generated
		}
		secret.Data[personKeyPublic] = []byte(pub)
		public = pub
		return controllerutil.SetControllerReference(d.owner, secret, r.Scheme)
	})
	return public, err
}

func (r doorReconciler) publishPersonKey(ctx context.Context, d door, public string) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: storePersonKeyMap, Namespace: d.namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		cm.Labels = storeLabels()
		cm.Data = map[string]string{personKeyPublic: public}
		return controllerutil.SetControllerReference(d.owner, cm, r.Scheme)
	})
	return err
}

// applyPersonKey mounts the Moot's private person key into its door and tells the door where it
// is, so the door signs, for each question a person asks, who the turn is for.
func applyPersonKey(spec *corev1.PodSpec) {
	if len(spec.Containers) == 0 {
		return
	}
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: personKeyVolume, VolumeSource: corev1.VolumeSource{
		Secret: &corev1.SecretVolumeSource{
			SecretName: personKeySecretName,
			Items:      []corev1.KeyToPath{{Key: personKeyPrivate, Path: personKeyPrivate}},
		},
	}})
	c := &spec.Containers[0]
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{
		Name: personKeyVolume, MountPath: personKeyMountDir, ReadOnly: true})
	c.Env = append(c.Env, corev1.EnvVar{Name: identity.EnvPersonKeyFile, Value: personKeyMountDir + "/" + personKeyPrivate})
}

// personKeyAnnotation holds a fingerprint of the Moot's public person key on the door's pod
// template. The door reads its private key once at start, so a key the operator replaced rolls the
// door, and it signs with the key the store now accepts.
const personKeyAnnotation = "kubemoot.ai/person-key-fingerprint"

// annotatePersonKey stamps the door's pod template with the fingerprint of the Moot's key.
func (r doorReconciler) annotatePersonKey(ctx context.Context, d door, dep *appsv1.Deployment) error {
	secret := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Namespace: d.namespace, Name: personKeySecretName}, secret)
	if errors.IsNotFound(err) {
		return nil // reconcilePersonKey makes it before the door is built; a door built alone has none yet
	}
	if err != nil {
		return fmt.Errorf("read the person assertion key: %w", err)
	}
	sum := sha256.Sum256(secret.Data[personKeyPublic])
	if dep.Spec.Template.Annotations == nil {
		dep.Spec.Template.Annotations = map[string]string{}
	}
	dep.Spec.Template.Annotations[personKeyAnnotation] = hex.EncodeToString(sum[:8])
	return nil
}
