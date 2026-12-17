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
	"fmt"
	"sort"

	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

// archetypeModules lists the PromptModules of an archetype in the operator's namespace: the files the
// chart rendered from the archetype's directory, labelled with its layer and name.
func archetypeModules(ctx context.Context, c client.Reader, layer promptlayers.Layer, name string) ([]kubemootv1alpha1.PromptModule, error) {
	list := &kubemootv1alpha1.PromptModuleList{}
	err := c.List(ctx, list, client.InNamespace(operatorNamespace()),
		client.MatchingLabels{labelLayer: string(layer), labelArchetype: name})
	if err != nil {
		return nil, fmt.Errorf("listing the %s PromptModules of archetype %s: %w", layer, name, err)
	}
	return list.Items, nil
}

// archetypeFileList is the sorted file names of the modules that name no role.
func archetypeFileList(modules []kubemootv1alpha1.PromptModule) []string {
	return fileNamesOfRole(modules, "")
}

// fileNamesOfRole is the sorted file names of the modules labelled with role ("" for the role-less ones).
func fileNamesOfRole(modules []kubemootv1alpha1.PromptModule, role string) []string {
	var names []string
	for i := range modules {
		if modules[i].Labels[annoRole] == role && modules[i].Spec.File != "" {
			names = append(names, modules[i].Spec.File)
		}
	}
	sort.Strings(names)
	return names
}

// crewArchetypeFiles groups the modules of a CrewArchetype: the files that name no role first, then each
// role, sorted by role.
func crewArchetypeFiles(modules []kubemootv1alpha1.PromptModule) []kubemootv1alpha1.CrewArchetypeFiles {
	roles := map[string]bool{}
	for i := range modules {
		if r := modules[i].Labels[annoRole]; r != "" {
			roles[r] = true
		}
	}
	var out []kubemootv1alpha1.CrewArchetypeFiles
	if files := fileNamesOfRole(modules, ""); len(files) > 0 {
		out = append(out, kubemootv1alpha1.CrewArchetypeFiles{Files: files})
	}
	names := make([]string, 0, len(roles))
	for r := range roles {
		names = append(names, r)
	}
	sort.Strings(names)
	for _, r := range names {
		out = append(out, kubemootv1alpha1.CrewArchetypeFiles{Role: r, Files: fileNamesOfRole(modules, r)})
	}
	return out
}

// archetypeOfModule maps a PromptModule of an archetype layer to the archetype it belongs to, so the
// archetype's status follows its files. A module of another layer maps to nothing.
func archetypeOfModule(layer promptlayers.Layer) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
		if obj.GetNamespace() != operatorNamespace() || obj.GetLabels()[labelLayer] != string(layer) {
			return nil
		}
		name := obj.GetLabels()[labelArchetype]
		if name == "" {
			return nil
		}
		return []ctrl.Request{{NamespacedName: types.NamespacedName{Name: name}}}
	})
}
