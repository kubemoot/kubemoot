/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
*/

package controller

import (
	"context"
	"fmt"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

// MootArchetypeReconciler records, for each MootArchetype, that it is readable and the files it resolved.
type MootArchetypeReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=mootarchetypes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mootarchetypes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mootarchetypes/finalizers,verbs=update

func (r *MootArchetypeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	arch := &kubemootv1alpha1.MootArchetype{}
	if err := r.Get(ctx, req.NamespacedName, arch); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	modules, err := archetypeModules(ctx, r.Client, promptlayers.LayerMootArchetype, arch.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	base := arch.DeepCopy()
	arch.Status.Valid = true
	arch.Status.Files = archetypeFileList(modules)
	// A MootArchetype declares no signals: its files name none.
	meta.SetStatusCondition(&arch.Status.Conditions, signalsCondition("MootArchetype", arch.Name, nil, modules, arch.Generation))
	arch.Status.Message = fmt.Sprintf("archetype %q has %d files", arch.Name, len(arch.Status.Files))
	if equality.Semantic.DeepEqual(base.Status, arch.Status) {
		return ctrl.Result{}, nil
	}
	if err := r.Status().Patch(ctx, arch, client.MergeFrom(base)); err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *MootArchetypeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Scheme = mgr.GetScheme()
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.MootArchetype{}).
		Watches(&kubemootv1alpha1.PromptModule{}, archetypeOfModule(promptlayers.LayerMootArchetype)).
		Complete(r)
}
