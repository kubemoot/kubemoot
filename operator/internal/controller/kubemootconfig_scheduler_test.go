/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func placementDeployment(namespace string, desired, ready int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name: "kubemoot-operator-placement-service", Namespace: namespace,
			Labels: map[string]string{labelComponent: componentPlacementService},
		},
		Spec:   appsv1.DeploymentSpec{Replicas: &desired},
		Status: appsv1.DeploymentStatus{ReadyReplicas: ready},
	}
}

// placementPod is a placement service Pod; the leader carries the role label, every replica can be Ready.
func placementPod(name string, leader, ready bool) *corev1.Pod {
	labels := map[string]string{labelComponent: componentPlacementService}
	if leader {
		labels[labelPlacementRole] = placementRoleLeader
	}
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: defaultOperatorNamespace, Labels: labels},
		Status:     corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}}},
	}
}

func schedulerScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

// reconcileScheduler reconciles the default KubemootConfig beside the given objects and returns
// the reconciler (whose cache a Crew reads) and the stored condition.
func reconcileScheduler(t *testing.T, objs ...client.Object) (*KubemootConfigReconciler, *metav1.Condition) {
	t.Helper()
	scheme := schedulerScheme(t)
	cfg := &kubemootv1alpha1.KubemootConfig{ObjectMeta: metav1.ObjectMeta{Name: DefaultKubemootConfigName}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objs, cfg)...).
		WithStatusSubresource(&kubemootv1alpha1.KubemootConfig{}).Build()
	r := &KubemootConfigReconciler{Client: c, Scheme: scheme, ConfigCache: NewConfigCache()}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: DefaultKubemootConfigName}}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	got := &kubemootv1alpha1.KubemootConfig{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: DefaultKubemootConfigName}, got); err != nil {
		t.Fatal(err)
	}
	return r, meta.FindStatusCondition(got.Status.Conditions, conditionTypeSchedulerAvailable)
}

func requireScheduler(t *testing.T, got *metav1.Condition, status metav1.ConditionStatus, reason string) {
	t.Helper()
	if got == nil || got.Status != status || got.Reason != reason {
		t.Fatalf("SchedulerAvailable %+v, want %s (%s)", got, status, reason)
	}
}

func TestSchedulerConditionFollowsTheDeployment(t *testing.T) {
	now := metav1.Now()
	cases := []struct {
		name   string
		deps   []appsv1.Deployment
		pods   []corev1.Pod
		status metav1.ConditionStatus
		reason string
	}{
		{"no Deployment", nil, nil, metav1.ConditionFalse, reasonPlacementServiceMissing},
		{"no replica Ready", []appsv1.Deployment{*placementDeployment("kubemoot", 2, 0)}, nil, metav1.ConditionFalse, reasonPlacementServiceNotReady},
		{"both replicas Ready and no leader yet", []appsv1.Deployment{*placementDeployment("kubemoot", 2, 2)},
			[]corev1.Pod{*placementPod("a", false, true), *placementPod("b", false, true)},
			metav1.ConditionFalse, reasonPlacementServiceNotReady},
		{"the leader is Ready beside a Ready standby", []appsv1.Deployment{*placementDeployment("kubemoot", 2, 2)},
			[]corev1.Pod{*placementPod("a", true, true), *placementPod("b", false, true)},
			metav1.ConditionTrue, reasonPlacementServiceReady},
		{"two Ready Pods carry the leader label", []appsv1.Deployment{*placementDeployment("kubemoot", 2, 2)},
			[]corev1.Pod{*placementPod("b", true, true), *placementPod("a", true, true)},
			metav1.ConditionTrue, reasonPlacementServiceStaleLeaderLabel},
		{"a labelled leader that is not Ready", []appsv1.Deployment{*placementDeployment("kubemoot", 2, 1)},
			[]corev1.Pod{*placementPod("a", true, false)}, metav1.ConditionFalse, reasonPlacementServiceNotReady},
		{"a Deployment with no replica count and none Ready", []appsv1.Deployment{{}}, nil, metav1.ConditionFalse, reasonPlacementServiceNotReady},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := schedulerCondition(tc.deps, tc.pods, now)
			requireScheduler(t, &c, tc.status, tc.reason)
			if c.Type != conditionTypeSchedulerAvailable || c.Message == "" {
				t.Fatalf("condition %+v", c)
			}
		})
	}
}

func TestStaleLeaderLabelNamesTheLabelledPods(t *testing.T) {
	c := schedulerCondition([]appsv1.Deployment{*placementDeployment("kubemoot", 2, 2)},
		[]corev1.Pod{*placementPod("b", true, true), *placementPod("a", true, true), *placementPod("c", false, true)}, metav1.Now())
	if !strings.Contains(c.Message, "a, b") || strings.Contains(c.Message, "c)") {
		t.Fatalf("message %q should name the two labelled Pods, sorted, and not the standby", c.Message)
	}
}

func TestReconcileSetsSchedulerAvailableFromTheDeployment(t *testing.T) {
	t.Run("Deployment missing", func(t *testing.T) {
		_, got := reconcileScheduler(t)
		requireScheduler(t, got, metav1.ConditionFalse, reasonPlacementServiceMissing)
	})
	t.Run("Deployment not Ready", func(t *testing.T) {
		_, got := reconcileScheduler(t, placementDeployment(defaultOperatorNamespace, 1, 0))
		requireScheduler(t, got, metav1.ConditionFalse, reasonPlacementServiceNotReady)
	})
	t.Run("Deployment Ready", func(t *testing.T) {
		_, got := reconcileScheduler(t, placementDeployment(defaultOperatorNamespace, 1, 1),
			placementPod("a", true, true))
		requireScheduler(t, got, metav1.ConditionTrue, reasonPlacementServiceReady)
	})
	t.Run("replicas Ready but no leader label", func(t *testing.T) {
		_, got := reconcileScheduler(t, placementDeployment(defaultOperatorNamespace, 2, 2),
			placementPod("a", false, true), placementPod("b", false, true))
		requireScheduler(t, got, metav1.ConditionFalse, reasonPlacementServiceNotReady)
	})
	t.Run("a placement service in another namespace does not count", func(t *testing.T) {
		_, got := reconcileScheduler(t, placementDeployment("elsewhere", 1, 1))
		requireScheduler(t, got, metav1.ConditionFalse, reasonPlacementServiceMissing)
	})
}

func TestReconcileSchedulerUnreadableIsUnknownNotFalse(t *testing.T) {
	scheme := schedulerScheme(t)
	cfg := &kubemootv1alpha1.KubemootConfig{ObjectMeta: metav1.ObjectMeta{Name: DefaultKubemootConfigName}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cfg).
		WithStatusSubresource(&kubemootv1alpha1.KubemootConfig{}).
		WithInterceptorFuncs(interceptor.Funcs{List: func(ctx context.Context, cl client.WithWatch, l client.ObjectList, o ...client.ListOption) error {
			if _, ok := l.(*appsv1.DeploymentList); ok {
				return errors.New("forbidden")
			}
			return cl.List(ctx, l, o...)
		}}).Build()
	r := &KubemootConfigReconciler{Client: c, Scheme: scheme, ConfigCache: NewConfigCache()}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: DefaultKubemootConfigName}}); err == nil {
		t.Fatal("an unreadable scheduler returns the error so it is retried")
	}
	got := &kubemootv1alpha1.KubemootConfig{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: DefaultKubemootConfigName}, got); err != nil {
		t.Fatal(err)
	}
	requireScheduler(t, meta.FindStatusCondition(got.Status.Conditions, conditionTypeSchedulerAvailable),
		metav1.ConditionUnknown, reasonPlacementServiceUnobserved)
	if _, down := r.ConfigCache.schedulerUnavailableMessage(); down {
		t.Fatal("an unobserved scheduler must not make a Crew say it is unavailable")
	}
}

// A Crew shows the scheduler's absence in CapacityAvailable, and only an observed absence.
func TestCrewCapacityFollowsTheScheduler(t *testing.T) {
	healthy := agentIn(testRoleCoordinator, agentPhaseRunning, "")
	cases := []struct {
		name       string
		objs       []client.Object
		wantStatus metav1.ConditionStatus
		wantReason string
	}{
		{"scheduler missing", nil, metav1.ConditionFalse, reasonSchedulerUnavailable},
		{"scheduler not Ready", []client.Object{placementDeployment(defaultOperatorNamespace, 1, 0)}, metav1.ConditionFalse, reasonSchedulerUnavailable},
		{"scheduler Ready", []client.Object{placementDeployment(defaultOperatorNamespace, 1, 1), placementPod("a", true, true)}, metav1.ConditionTrue, reasonModelAvailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kc, _ := reconcileScheduler(t, tc.objs...)
			crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: testCrewNamespace, Generation: 2}}
			r := &CrewReconciler{Client: crewStatusClient(t, crew), ConfigCache: kc.ConfigCache}
			a := assessCrew([]kubemootv1alpha1.Agent{healthy}, testRoleCoordinator)
			if _, err := r.updateAssessedStatus(context.Background(), crew, a); err != nil {
				t.Fatal(err)
			}
			requireCrewCondition(t, crew, conditionTypeCapacityAvailable, tc.wantStatus, tc.wantReason)
			requireCrewCondition(t, crew, conditionTypeReady, metav1.ConditionTrue, reasonCrewReconciled)
		})
	}
}

func TestSchedulerDownAnswersEvenWhenTheAgentsSayNothing(t *testing.T) {
	kc, _ := reconcileScheduler(t)
	r := &CrewReconciler{ConfigCache: kc.ConfigCache}
	got := r.withScheduler(nil)
	if got == nil || got.status != metav1.ConditionFalse || got.reason != reasonSchedulerUnavailable {
		t.Fatalf("got %+v, want False (%s)", got, reasonSchedulerUnavailable)
	}
}

func TestReconcileRetriesAnUnreadableScheduler(t *testing.T) {
	scheme := schedulerScheme(t)
	cfg := &kubemootv1alpha1.KubemootConfig{ObjectMeta: metav1.ObjectMeta{Name: DefaultKubemootConfigName}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cfg).
		WithStatusSubresource(&kubemootv1alpha1.KubemootConfig{}).
		WithInterceptorFuncs(interceptor.Funcs{List: func(ctx context.Context, cl client.WithWatch, l client.ObjectList, o ...client.ListOption) error {
			if _, ok := l.(*appsv1.DeploymentList); ok {
				return errors.New("forbidden")
			}
			return cl.List(ctx, l, o...)
		}}).Build()
	r := &KubemootConfigReconciler{Client: c, Scheme: scheme, ConfigCache: NewConfigCache()}
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: DefaultKubemootConfigName}})
	if err == nil || res.RequeueAfter != 0 {
		t.Fatalf("got %+v %v, want the read error returned for controller-runtime's backoff", res, err)
	}
	_, good := reconcileScheduler(t, placementDeployment(defaultOperatorNamespace, 1, 1),
		placementPod("a", true, true))
	requireScheduler(t, good, metav1.ConditionTrue, reasonPlacementServiceReady)
}

func TestCrewWithoutConfigCacheKeepsItsOwnCapacity(t *testing.T) {
	r := &CrewReconciler{}
	own := &crewCapacity{metav1.ConditionTrue, reasonModelAvailable, "ok"}
	if got := r.withScheduler(own); got != own {
		t.Fatalf("got %+v, want the agents' own capacity", got)
	}
	if got := r.withScheduler(nil); got != nil {
		t.Fatalf("got %+v, want none", got)
	}
}

func TestWatchPlacementServiceFiltersByLabelAndReadiness(t *testing.T) {
	_, _, pred := watchPlacementService()
	svc := placementDeployment(defaultOperatorNamespace, 1, 0)
	other := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "x", Labels: map[string]string{labelComponent: "indexer"}}}
	ready := placementDeployment(defaultOperatorNamespace, 1, 1)
	scaled := placementDeployment(defaultOperatorNamespace, 2, 1)
	checks := []struct {
		name string
		got  bool
		want bool
	}{
		{"create of the service", pred.Create(event.CreateEvent{Object: svc}), true},
		{"create of another Deployment", pred.Create(event.CreateEvent{Object: other}), false},
		{"delete of the service", pred.Delete(event.DeleteEvent{Object: svc}), true},
		{"ready replicas change", pred.Update(event.UpdateEvent{ObjectOld: svc, ObjectNew: ready}), true},
		{"status noise with the same ready replicas", pred.Update(event.UpdateEvent{ObjectOld: ready, ObjectNew: ready.DeepCopy()}), false},
		{"replicas wanted change", pred.Update(event.UpdateEvent{ObjectOld: ready, ObjectNew: scaled}), true},
		{"update with an object that is not a Deployment", pred.Update(event.UpdateEvent{ObjectOld: &corev1.Pod{ObjectMeta: svc.ObjectMeta}, ObjectNew: svc}), false},
		{"update of another Deployment", pred.Update(event.UpdateEvent{ObjectOld: other, ObjectNew: other}), false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestWatchPlacementPodsFollowsTheLeaderLabelAndReadiness(t *testing.T) {
	_, _, pred := watchPlacementPods()
	standby := placementPod("a", false, true)
	leader := placementPod("a", true, true)
	leaderDown := placementPod("a", true, false)
	other := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "x", Labels: map[string]string{labelComponent: "not-the-placement-service"}}}
	checks := []struct {
		name string
		got  bool
		want bool
	}{
		{"create of a placement Pod", pred.Create(event.CreateEvent{Object: standby}), true},
		{"create of another Pod", pred.Create(event.CreateEvent{Object: other}), false},
		{"delete of a placement Pod", pred.Delete(event.DeleteEvent{Object: leader}), true},
		{"a standby takes the label", pred.Update(event.UpdateEvent{ObjectOld: standby, ObjectNew: leader}), true},
		{"the leader stops being Ready", pred.Update(event.UpdateEvent{ObjectOld: leader, ObjectNew: leaderDown}), true},
		{"a standby changes with no effect", pred.Update(event.UpdateEvent{ObjectOld: standby, ObjectNew: standby.DeepCopy()}), false},
		{"update of another Pod", pred.Update(event.UpdateEvent{ObjectOld: other, ObjectNew: other}), false},
		{"update with an object that is not a Pod", pred.Update(event.UpdateEvent{ObjectOld: &appsv1.Deployment{}, ObjectNew: leader}), false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}
