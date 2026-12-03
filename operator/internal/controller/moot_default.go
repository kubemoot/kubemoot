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
// Kubernetes' default namespace: identity required, no anonymous callers, nothing kept about people.
// An installer who wants other rules declares their own Moot, which is simply the Moot.
func defaultMoot(namespace string) *kubemootv1alpha1.Moot {
	off, on := false, true
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{
			Name: kubemootv1alpha1.MootName, Namespace: namespace,
			Labels: map[string]string{labelMadeBy: madeByOperatorValue},
		},
		Spec: kubemootv1alpha1.MootSpec{
			Door: &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{
				TokenReview: &on, AllowAnonymous: &off,
			}},
			Memory: &kubemootv1alpha1.MootMemory{PersonScope: &kubemootv1alpha1.PersonMemoryScope{Enabled: false}},
		},
	}
}

// ensureMoot returns the Moot of the Crew's namespace, making the default one when the namespace has
// none. A Moot that exists, declared or made, is never changed here: the operator only fills the gap.
func ensureMoot(ctx context.Context, c client.Client, namespace string) (*kubemootv1alpha1.Moot, error) {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil || moot != nil {
		return moot, err
	}
	moot = defaultMoot(namespace)
	if err := c.Create(ctx, moot); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return mootOf(ctx, c, namespace)
		}
		return nil, err
	}
	return moot, nil
}
