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
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// labelMadeBy marks a Moot the operator made, as opposed to one an installer declared.
const (
	labelMadeBy         = "kubemoot.ai/made-by"
	madeByOperatorValue = "operator"
)

// defaultMoot is the Moot the operator makes for a namespace that has Crews and no Moot, like
// Kubernetes' default namespace: named after the namespace, pattern * (so it is the namespace's Moot by
// name), using the namespace that already exists without ever deleting it (isDefaultMoot), identity required, no anonymous callers, nothing
// kept about people. An installer who wants other rules declares their own Moot, which is simply the Moot.
func defaultMoot(namespace string) *kubemootv1alpha1.Moot {
	off, on := false, true
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{
			Name:   namespace,
			Labels: map[string]string{labelMadeBy: madeByOperatorValue},
		},
		Spec: kubemootv1alpha1.MootSpec{
			NamespacePattern: kubemootv1alpha1.DefaultMootNamespacePattern,
			Door: &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{
				TokenReview: &on, AllowAnonymous: &off,
			}},
			Memory: &kubemootv1alpha1.MootMemory{PersonScope: &kubemootv1alpha1.PersonMemoryScope{Enabled: false}},
		},
	}
}

// mootLabelledOn is the Moot a namespace's ownership label names, when it names another Moot than the
// default one: the namespace is that Moot's even when its status has not reached this reader yet, so no
// default Moot is made over it. The Moot's status.namespace is filled in for the caller, which goes on with
// the namespace the label names. It is nil when the namespace is not labelled or does not exist. A label
// that names a Moot that is not there is an error, never a reason to make another.
func mootLabelledOn(ctx context.Context, c client.Reader, namespace string) (*kubemootv1alpha1.Moot, error) {
	ns := &corev1.Namespace{}
	if err := c.Get(ctx, client.ObjectKey{Name: namespace}, ns); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	name := ns.Labels[kubemootv1alpha1.MootNamespaceLabel]
	if name == "" || name == namespace {
		return nil, nil
	}
	moot := &kubemootv1alpha1.Moot{}
	if err := c.Get(ctx, client.ObjectKey{Name: name}, moot); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("namespace %q is labelled for Moot %q, which does not exist", namespace, name)
		}
		return nil, err
	}
	if moot.Status.Namespace == "" {
		moot.Status.Namespace = namespace
	}
	return moot, nil
}

// errMootNameTaken says a Moot named like the namespace exists and owns another namespace, so the
// default Moot cannot take the name.
var errMootNameTaken = errors.New("a Moot is already named like the namespace")

// ensureMoot returns the Moot that owns the Crew's namespace, making the default one when none does.
// A Moot that exists, declared or made, is never changed here: the operator only fills the gap. A Moot
// named like the namespace that owns another namespace is reported, never replaced.
func ensureMoot(ctx context.Context, c client.Client, namespace string) (*kubemootv1alpha1.Moot, error) {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil || moot != nil {
		return moot, err
	}
	if owner, err := mootLabelledOn(ctx, c, namespace); err != nil || owner != nil {
		return owner, err
	}
	moot = defaultMoot(namespace)
	err = c.Create(ctx, moot)
	switch {
	case err == nil:
	case apierrors.IsAlreadyExists(err):
		moot = &kubemootv1alpha1.Moot{}
		if err := c.Get(ctx, client.ObjectKey{Name: namespace}, moot); err != nil {
			return nil, err
		}
		if moot.Labels[labelMadeBy] != madeByOperatorValue {
			return nil, fmt.Errorf("%w: Moot %q does not own namespace %q", errMootNameTaken, namespace, namespace)
		}
	default:
		return nil, err
	}
	// The default Moot owns the namespace of its own name. The Moot controller records it in status next;
	// the Crew goes on with the namespace it will record.
	moot.Status.Namespace = namespace
	return moot, nil
}
