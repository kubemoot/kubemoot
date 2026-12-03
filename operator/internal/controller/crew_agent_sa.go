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

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// ensureAgentServiceAccount makes the ServiceAccount the crew's agents run as unless an Agent names its
// own. It is the crew's alone, so the Moot's store can tell one crew's agents from another's, and it
// mounts no API token: the agents present a projected token with the store's audience instead.
func (r *CrewReconciler) ensureAgentServiceAccount(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: crewAgentServiceAccount(crew.Name), Namespace: crew.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = map[string]string{labelCrew: crew.Name, labelManagedBy: managedByValue}
		sa.AutomountServiceAccountToken = boolPtr(false)
		return controllerutil.SetControllerReference(crew, sa, r.Scheme)
	})
	return err
}
