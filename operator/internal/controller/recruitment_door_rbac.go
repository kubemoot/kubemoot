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

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// doorRecruitRules are what the Moot's door holds on Recruitments, in the Moot's namespace only: it reads them to
// list what a caller may decide and patches the status of the one it records a decision on. It creates, updates and
// deletes none: the operator makes and moves every Recruitment.
func doorRecruitRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		{APIGroups: []string{"kubemoot.ai"}, Resources: []string{"recruitments"}, Verbs: []string{verbGet, verbList}},
		{APIGroups: []string{"kubemoot.ai"}, Resources: []string{"recruitments/status"}, Verbs: []string{verbPatch}},
	}
}

// reconcileRecruitRBAC gives the door its namespaced rights on Recruitments.
func (r doorReconciler) reconcileRecruitRBAC(ctx context.Context, d door) error {
	name := d.rbacName() + "-recruitments"
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: d.namespace}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, role, func() error {
		role.Labels = d.labels()
		role.Rules = doorRecruitRules()
		return controllerutil.SetControllerReference(d.owner, role, r.Scheme)
	}); err != nil {
		return err
	}
	binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: d.namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, binding, func() error {
		binding.Labels = d.labels()
		binding.RoleRef = rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: name}
		binding.Subjects = []rbacv1.Subject{{Kind: "ServiceAccount", Name: d.name, Namespace: d.namespace}}
		return controllerutil.SetControllerReference(d.owner, binding, r.Scheme)
	})
	return err
}
