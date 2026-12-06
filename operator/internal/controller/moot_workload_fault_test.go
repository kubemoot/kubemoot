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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	faultTestDoor       = "door"
	faultTestNoNodes    = "0/3 nodes are available"
	faultTestPullSecret = "registry"
)

func waitingPod(name, reason string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Labels: map[string]string{esAppKey: faultTestDoor}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: accountGatewayContainer,
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}}}}}
}

func TestPodWaitingCauseNamesWhatKeepsAPodFromStarting(t *testing.T) {
	for _, reason := range []string{waitImagePullBackOff, waitErrImagePull, waitCrashLoopBackOff} {
		want := "container " + accountGatewayContainer + " is " + reason
		if got := podWaitingCause(waitingPod("p", reason)); got != want {
			t.Errorf("%s: got %q, want %q", reason, got, want)
		}
	}
	for _, reason := range []string{"ContainerCreating", "PodInitializing", ""} {
		if got := podWaitingCause(waitingPod("p", reason)); got != "" {
			t.Errorf("%q is starting, not stuck: got %q", reason, got)
		}
	}
}

func TestPodWaitingCauseNamesAPodNoNodeCanTake(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "p"}, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
		Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: faultTestNoNodes}}}}
	if got := podWaitingCause(pod); got != "pod p is Unschedulable: 0/3 nodes are available" {
		t.Errorf("got %q", got)
	}
	pod.Status.Conditions[0].Status = corev1.ConditionTrue
	if got := podWaitingCause(pod); got != "" {
		t.Errorf("a scheduled pod has no cause: %q", got)
	}
}

func TestPodWaitingCauseReadsInitContainersToo(t *testing.T) {
	pod := &corev1.Pod{Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "init",
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waitErrImagePull}}}}}}
	if got := podWaitingCause(pod); got != "container init is ErrImagePull" {
		t.Errorf("got %q", got)
	}
}

func TestStartingMessageAddsTheCauseOnlyWhenThereIsOne(t *testing.T) {
	sel := map[string]string{esAppKey: faultTestDoor}
	other := waitingPod("other", waitImagePullBackOff)
	other.Labels = map[string]string{esAppKey: "another"}
	cases := map[string]struct {
		pods []client.Object
		want string
	}{
		"no pods":              {nil, startingDoor},
		"a pod still starting": {[]client.Object{waitingPod("a", "ContainerCreating")}, startingDoor},
		"a pod of another app": {[]client.Object{other}, startingDoor},
		"image pull backoff":   {[]client.Object{waitingPod("a", waitImagePullBackOff)}, startingDoor[:len(startingDoor)-1] + ", but container " + accountGatewayContainer + " is " + waitImagePullBackOff + "."},
		"the first by name wins": {[]client.Object{waitingPod("b", waitCrashLoopBackOff), waitingPod("a", waitErrImagePull)},
			startingDoor[:len(startingDoor)-1] + ", but container " + accountGatewayContainer + " is " + waitErrImagePull + "."},
	}
	for name, tc := range cases {
		c := fake.NewClientBuilder().WithObjects(tc.pods...).Build()
		if got := startingMessage(context.Background(), c, faultTestDoor, "ns", sel); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestMootWorkloadPodChangedPassesOnlyAChangedCauseOfAManagedPod(t *testing.T) {
	p := mootWorkloadPodChanged()
	stuck := waitingPod("a", waitImagePullBackOff)
	stuck.Labels = map[string]string{labelManagedBy: managedByValue}
	fine := stuck.DeepCopy()
	fine.Status = corev1.PodStatus{}
	foreign := stuck.DeepCopy()
	foreign.Labels = nil

	if !p.Update(event.UpdateEvent{ObjectOld: fine, ObjectNew: stuck}) {
		t.Error("a pod that falls into ImagePullBackOff wakes the Moot")
	}
	if !p.Update(event.UpdateEvent{ObjectOld: stuck, ObjectNew: fine}) {
		t.Error("a pod that leaves it wakes the Moot")
	}
	if p.Update(event.UpdateEvent{ObjectOld: stuck, ObjectNew: stuck.DeepCopy()}) {
		t.Error("a status write that changes no cause wakes nothing")
	}
	if p.Update(event.UpdateEvent{ObjectOld: fine, ObjectNew: foreign}) || p.Create(event.CreateEvent{Object: foreign}) {
		t.Error("a pod the install did not make wakes nothing")
	}
	if !p.Create(event.CreateEvent{Object: stuck}) || !p.Delete(event.DeleteEvent{Object: stuck}) || p.Generic(event.GenericEvent{Object: stuck}) {
		t.Error("create and delete of a stuck pod wake the Moot; generic never")
	}
	if !strings.Contains(podWaitingCause(stuck), waitImagePullBackOff) {
		t.Error("the fixture is stuck")
	}
}

func TestAMootCopiesThePullSecretWhenItCreatesItsNamespace(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", "op-ns")
	t.Setenv(secretSourceNamespacesEnv, "")
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: faultTestPullSecret, Namespace: "op-ns"},
		Type: corev1.SecretTypeDockerConfigJson, Data: map[string][]byte{corev1.DockerConfigJsonKey: []byte("{}")}}
	moot := newMootNamed(selCrew, "")
	c := mootFakeClient(t, moot, source)
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
		Defaults: kubemootv1alpha1.DefaultConfig{ImagePullSecrets: []corev1.LocalObjectReference{{Name: faultTestPullSecret}}}}})
	r := &MootReconciler{Client: c, ConfigCache: cache}

	if owned, err := r.takeNamespace(context.Background(), moot); err != nil || !owned {
		t.Fatalf("takeNamespace = %v, %v", owned, err)
	}
	got := &corev1.Secret{}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: moot.Status.Namespace, Name: faultTestPullSecret}, got); err != nil {
		t.Fatalf("the pull secret is not in the Moot's namespace: %v", err)
	}
}

func TestAMootWithoutInstallSettingsCopiesNothing(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", "op-ns")
	moot := newMootNamed(selCrew, "")
	r := &MootReconciler{Client: mootFakeClient(t, moot)}
	if owned, err := r.takeNamespace(context.Background(), moot); err != nil || !owned {
		t.Fatalf("a status-only reconciler still takes the namespace: %v, %v", owned, err)
	}
}

func TestAMootRetriesWhileAConfiguredPullSecretCouldNotBeCopied(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", "op-ns")
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: faultTestPullSecret, Namespace: "op-ns"}}
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
		Defaults: kubemootv1alpha1.DefaultConfig{ImagePullSecrets: []corev1.LocalObjectReference{{Name: faultTestPullSecret}, {Name: rjAbsent}}}}})
	c := fake.NewClientBuilder().WithObjects(source).Build()

	// the copy fails (the secret is not allowed as a source here), so the reconcile errs and is retried
	t.Setenv(secretSourceNamespacesEnv, "")
	if got := uncopiedPullSecrets(context.Background(), c, cache, "team"); len(got) != 1 || got[0] != faultTestPullSecret {
		t.Errorf("uncopied = %v: the secret that exists at its source and not in the namespace; one whose source is absent is not retried", got)
	}
	replicateImagePullSecrets(context.Background(), c, cache, "team")
	if got := uncopiedPullSecrets(context.Background(), c, cache, "team"); len(got) != 0 {
		t.Errorf("uncopied after the copy = %v", got)
	}
}
