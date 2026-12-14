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
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const templateNS = "template-team"

func templateAgent(name string, template bool) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: templateNS, Labels: map[string]string{labelCrew: "crew"}},
		Spec:       kubemootv1alpha1.AgentSpec{Template: template, Capabilities: []string{testReasoning}},
	}
}

// A template Agent is dormant: reconciling it records Template=True and makes no Deployment, Service,
// ConfigMap or pod, and a second reconcile changes nothing.
func TestTemplateAgentIsDormant(t *testing.T) {
	ctx := context.Background()
	scheme := gatewayScheme(t)
	agent := templateAgent("tmpl", true)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(agent).WithStatusSubresource(agent).Build()
	r := &AgentReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache()}
	key := types.NamespacedName{Name: "tmpl", Namespace: templateNS}
	for i := 0; i < 2; i++ {
		res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		if err != nil || res.Requeue || res.RequeueAfter != 0 {
			t.Fatalf("reconcile %d: %+v %v", i, res, err)
		}
	}
	got := &kubemootv1alpha1.Agent{}
	if err := cli.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, ConditionTemplate)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != reasonDormantTemplate {
		t.Errorf("condition = %+v", cond)
	}
	deployments := &appsv1.DeploymentList{}
	services := &corev1.ServiceList{}
	configMaps := &corev1.ConfigMapList{}
	if err := cli.List(ctx, deployments); err != nil || len(deployments.Items) != 0 {
		t.Errorf("deployments %d err %v", len(deployments.Items), err)
	}
	if err := cli.List(ctx, services); err != nil || len(services.Items) != 0 {
		t.Errorf("services %d err %v", len(services.Items), err)
	}
	if err := cli.List(ctx, configMaps); err != nil || len(configMaps.Items) != 0 {
		t.Errorf("configmaps %d err %v", len(configMaps.Items), err)
	}
}

// A template of a crew's label publishes no resume and counts as no analyst: it is nobody at the table.
func TestTemplateAgentIsNotAMemberOfAnyCrew(t *testing.T) {
	ctx := context.Background()
	scheme := gatewayScheme(t)
	coordinator := templateAgent("lead", false)
	coordinator.Spec.DiscussRole = "coordinator"
	member := templateAgent("member", false)
	tmpl := templateAgent("tmpl", true)
	tmpl.Spec.DiscussRole = "analyst"
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coordinator, member, tmpl).Build()
	r := &AgentReconciler{Client: cli, Scheme: scheme}
	resumes, err := r.compileCrewResumes(ctx, coordinator, "crew")
	if err != nil || len(resumes) != 1 || resumes[0].Name != "member" {
		t.Errorf("resumes = %+v err %v", resumes, err)
	}
	if r.crewHasAnalysts(ctx, templateNS) {
		t.Error("a template counted as the crew's analyst")
	}
}

func TestIsTemplateIsSafeOnNilAndFalseByDefault(t *testing.T) {
	if isTemplate(nil) || isTemplate(&kubemootv1alpha1.Agent{}) || !isTemplate(templateAgent("x", true)) {
		t.Error("isTemplate misreads the flag")
	}
}
