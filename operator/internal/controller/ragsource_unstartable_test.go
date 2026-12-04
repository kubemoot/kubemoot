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
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	missingBusSecret  = "nats.i.crew-grade-resumes"
	unstartableCrewNS = "crew-grade"
	unstartableCrew   = "grade"
)

// pendingPod is the indexer pod of a Job, Pending since age ago, mounting a Secret.
func pendingPod(job string, age time.Duration, secret string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: job + "-pod", Namespace: rbacTestNS, CreationTimestamp: metav1.NewTime(time.Now().Add(-age)),
			Labels: map[string]string{labelRAGSource: npDocs, labelComponent: componentIndexer, "job-name": job},
		},
		Spec: corev1.PodSpec{
			Volumes:    []corev1.Volume{{Name: "bus", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secret}}}},
			Containers: []corev1.Container{{Name: componentIndexer}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
}

func TestAPodThatMountsASecretThatIsNeverMadeCannotStart(t *testing.T) {
	f := newFailingFixture(t)
	ctx := context.Background()
	if got := f.r.missingMount(ctx, pendingPod("j", time.Hour, missingBusSecret)); !strings.Contains(got, missingBusSecret) {
		t.Errorf("reason = %q, want the missing Secret named", got)
	}
	if err := f.r.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: missingBusSecret, Namespace: rbacTestNS}}); err != nil {
		t.Fatal(err)
	}
	if got := f.r.missingMount(ctx, pendingPod("j", time.Hour, missingBusSecret)); got != "" {
		t.Errorf("reason = %q with the Secret there, want none", got)
	}
}

func TestOnlyAPendingPodPastTheGraceCannotStart(t *testing.T) {
	f := newFailingFixture(t)
	ctx := context.Background()
	now := time.Now()
	if got := f.r.podCannotStart(ctx, pendingPod("j", unstartableGrace/2, missingBusSecret), now); got != "" {
		t.Errorf("a young pod: %q, want none: the kubelet and the operator are still starting it", got)
	}
	running := pendingPod("j", time.Hour, missingBusSecret)
	running.Status.Phase = corev1.PodRunning
	if got := f.r.podCannotStart(ctx, running, now); got != "" {
		t.Errorf("a running pod: %q", got)
	}
	if got := f.r.podCannotStart(ctx, pendingPod("j", time.Hour, missingBusSecret), now); got == "" {
		t.Error("an old Pending pod that mounts a Secret that does not exist cannot start")
	}
}

func TestOtherWaysAPodCannotStart(t *testing.T) {
	f := newFailingFixture(t)
	ctx := context.Background()
	if err := f.r.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: missingBusSecret, Namespace: rbacTestNS}}); err != nil {
		t.Fatal(err)
	}
	unschedulable := pendingPod("j", time.Hour, missingBusSecret)
	unschedulable.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: "0/3 nodes are available"}}
	// An hour with no node that fits: no node is coming.
	unschedulable.Status.Conditions[0].LastTransitionTime = metav1.NewTime(time.Now().Add(-time.Hour))
	if got := f.r.podCannotStart(ctx, unschedulable, time.Now()); !strings.Contains(got, "no node that fits") || !strings.Contains(got, "0/3 nodes") {
		t.Errorf("unschedulable for an hour: %q", got)
	}
	pull := pendingPod("j", time.Hour, missingBusSecret)
	pull.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: componentIndexer, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "back-off pulling image"}}}}
	if got := f.r.podCannotStart(ctx, pull, time.Now()); !strings.Contains(got, "ImagePullBackOff") {
		t.Errorf("image pull: %q", got)
	}
	creating := pendingPod("j", time.Hour, missingBusSecret)
	creating.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: componentIndexer, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
	if got := f.r.podCannotStart(ctx, creating, time.Now()); got != "" {
		t.Errorf("a container that is only being created is not stuck: %q", got)
	}
	optional := pendingPod("j", time.Hour, "never-made")
	yes := true
	optional.Spec.Volumes[0].Secret.Optional = &yes
	if got := f.r.podCannotStart(ctx, optional, time.Now()); got != "" {
		t.Errorf("an optional Secret may be missing: %q", got)
	}
}

// A pod that never starts never fails; the operator ends its Job as a failed build with the reason, and the
// next attempt waits out the backoff.
func TestAnIndexerPodThatCannotStartIsAFailedBuildInTheBackoff(t *testing.T) {
	f := newFailingFixture(t)
	f.reconcile()
	job := f.rag.Status.LastJobName
	if err := f.r.Create(context.Background(), pendingPod(job, time.Hour, missingBusSecret)); err != nil {
		t.Fatal(err)
	}

	res := f.reconcile() // the Job is active: the check on the active Job finds the stuck pod

	fl := f.rag.Status.IndexFailures
	if fl == nil || fl.Count != 1 || !strings.Contains(fl.Reason, missingBusSecret) || res.RequeueAfter != time.Minute {
		t.Fatalf("failures %+v requeue %v, want one failure naming the Secret and a minute's wait", fl, res.RequeueAfter)
	}
	if !strings.Contains(f.rag.Status.Message, missingBusSecret) || f.rag.Status.Phase != phaseError {
		t.Errorf("phase %q message %q, want the reason on the status", f.rag.Status.Phase, f.rag.Status.Message)
	}
	err := f.r.Get(context.Background(), types.NamespacedName{Namespace: rbacTestNS, Name: job}, &batchv1.Job{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("the stuck Job must be gone (%v): the operator deletes it, a person does not", err)
	}
	before := countJobs(t, f.r)
	f.reconcile()
	if countJobs(t, f.r) != before {
		t.Error("a new Job started inside the backoff")
	}
}

// The same ending through the other path an active Job is looked at.
func TestAStuckJobIsEndedWhenItsStatusIsChecked(t *testing.T) {
	f := newFailingFixture(t)
	f.reconcile()
	job := f.rag.Status.LastJobName
	if err := f.r.Create(context.Background(), pendingPod(job, time.Hour, missingBusSecret)); err != nil {
		t.Fatal(err)
	}
	f.rag.Status.Phase = phaseIndexing

	if _, err := f.r.checkJobStatus(context.Background(), f.rag, f.em); err != nil {
		t.Fatal(err)
	}

	if f.rag.Status.IndexFailures == nil || !strings.Contains(f.rag.Status.IndexFailures.Reason, missingBusSecret) {
		t.Errorf("failures = %+v", f.rag.Status.IndexFailures)
	}
}

func TestAnIndexingJobHasASafetyNetDeadline(t *testing.T) {
	f := newFailingFixture(t)
	job := f.r.buildIndexingJob(f.rag, f.em, "docs-indexer-1")
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != indexJobDeadlineSeconds {
		t.Errorf("activeDeadlineSeconds = %v, want %d", job.Spec.ActiveDeadlineSeconds, indexJobDeadlineSeconds)
	}
}

// ---- a crew with no Crew resource gets no resume index ----

func resumeCoordinator() *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: testCoord, Namespace: unstartableCrewNS, UID: types.UID("c1"),
			Labels: map[string]string{labelCrew: unstartableCrew}},
		Spec: kubemootv1alpha1.AgentSpec{DiscussRole: roleCoordinator},
	}
}

func generatedResumeRAGSource(coord *kubemootv1alpha1.Agent) *kubemootv1alpha1.RAGSource {
	return &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{
		Name: resumeRAGSourceName(unstartableCrew), Namespace: coord.Namespace,
		Labels:          map[string]string{labelManagedBy: managedByValue, labelComponent: componentResumeRAG},
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(coord, kubemootv1alpha1.GroupVersion.WithKind("Agent"))},
	}}
}

func TestACrewWithNoCrewResourceGetsNoResumeIndexAndLosesAStaleOne(t *testing.T) {
	scheme := agentReconcileScheme(t)
	coord := resumeCoordinator()
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coord, generatedResumeRAGSource(coord)).Build()
	r := &AgentReconciler{Client: cl, Scheme: scheme}

	r.syncCrewResumes(context.Background(), coord)

	err := cl.Get(context.Background(), types.NamespacedName{Namespace: unstartableCrewNS, Name: resumeRAGSourceName(unstartableCrew)}, &kubemootv1alpha1.RAGSource{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("the stale resume RAGSource of a crew with no Crew resource must be removed by the operator (%v)", err)
	}
}

func TestACrewsOwnPersonMadeRAGSourceIsNotRemoved(t *testing.T) {
	scheme := agentReconcileScheme(t)
	coord := resumeCoordinator()
	mine := personMade(unstartableCrewNS, resumeRAGSourceName(unstartableCrew))
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coord, mine).Build()
	r := &AgentReconciler{Client: cl, Scheme: scheme}

	r.syncCrewResumes(context.Background(), coord)

	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(mine), &kubemootv1alpha1.RAGSource{}); err != nil {
		t.Errorf("a RAGSource a person made was removed: %v", err)
	}
}

func TestCrewExistsNeedsALiveCrewOfThatName(t *testing.T) {
	scheme := agentReconcileScheme(t)
	deleting := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "going", Namespace: unstartableCrewNS, Finalizers: []string{"x"}, DeletionTimestamp: &metav1.Time{Time: time.Now()}}}
	live := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: unstartableCrew, Namespace: unstartableCrewNS}}
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(live, deleting).Build()}
	for name, want := range map[string]bool{unstartableCrew: true, "going": false, testMismatchName: false} {
		if got := r.crewExists(context.Background(), unstartableCrewNS, name); got != want {
			t.Errorf("crewExists(%s) = %v, want %v", name, got, want)
		}
	}
}

// Unschedulable is the normal state while an autoscaler adds a node: it is not a failed build until it has lasted
// far longer than any node takes to come up, measured from when the pod became unschedulable.
func TestAnUnschedulablePodWaitsForAnAutoscalerBeforeItCountsAsFailed(t *testing.T) {
	f := newFailingFixture(t)
	ctx := context.Background()
	if err := f.r.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: missingBusSecret, Namespace: rbacTestNS}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	podFor := func(age, unschedulableFor time.Duration) *corev1.Pod {
		p := pendingPod("j", age, missingBusSecret)
		p.Status.Conditions = []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
			Message: "0/3 nodes are available", LastTransitionTime: metav1.NewTime(now.Add(-unschedulableFor)),
		}}
		return p
	}
	for name, tc := range map[string]struct {
		pod  *corev1.Pod
		want bool
	}{
		"three minutes: a node is being added":                        {podFor(3*time.Minute, 3*time.Minute), false},
		"ten minutes, longer than the two-minute rule":                {podFor(10*time.Minute, 10*time.Minute), false},
		"twenty-nine minutes":                                         {podFor(time.Hour, 29*time.Minute), false},
		"thirty-one minutes: no node is coming":                       {podFor(time.Hour, 31*time.Minute), true},
		"an old pod that only just became unschedulable is not stuck": {podFor(5*time.Hour, time.Minute), false},
	} {
		got := f.r.podCannotStart(ctx, tc.pod, now) != ""
		if got != tc.want {
			t.Errorf("%s: cannot start = %v, want %v", name, got, tc.want)
		}
	}
}

// What cannot clear by waiting for a node keeps the short rule.
func TestWhatCannotClearByWaitingFailsAfterTwoMinutes(t *testing.T) {
	f := newFailingFixture(t)
	ctx := context.Background()
	three := 3 * time.Minute
	pull := pendingPod("j", three, missingBusSecret)
	pull.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: componentIndexer, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull"}}}}
	create := pendingPod("j", three, missingBusSecret)
	create.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: componentIndexer, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CreateContainerConfigError"}}}}
	secret := pendingPod("j", three, missingBusSecret)
	configMap := pendingPod("j", three, "unused")
	configMap.Spec.Volumes = []corev1.Volume{{Name: "c", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: realmGone}}}}}
	for name, pod := range map[string]*corev1.Pod{"image pull": pull, "container create": create, "missing Secret": secret, "missing ConfigMap": configMap} {
		if f.r.podCannotStart(ctx, pod, time.Now()) == "" {
			t.Errorf("%s at three minutes: want a failed build", name)
		}
	}
}

// ---- the Crew a resume index depends on is watched, both ways ----

// crewResumeFixture is a coordinator and one specialist whose crew gets its Crew resource later.
type crewResumeFixture struct {
	t     *testing.T
	cl    client.Client
	r     *AgentReconciler
	coord *kubemootv1alpha1.Agent
	crew  *kubemootv1alpha1.Crew
	key   types.NamespacedName
}

func newCrewResumeFixture(t *testing.T) *crewResumeFixture {
	t.Helper()
	scheme := agentReconcileScheme(t)
	coord := resumeCoordinator()
	tooler := mkResumeAgent(unstartableCrewNS, "nodes", unstartableCrew, testRoleTooler, nil)
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coord, tooler).Build()
	return &crewResumeFixture{t: t, cl: cl, coord: coord,
		r:    &AgentReconciler{Client: cl, Scheme: scheme, ConfigCache: configWithDefault(testNomicEmbed)},
		crew: &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: unstartableCrew, Namespace: unstartableCrewNS}},
		key:  types.NamespacedName{Namespace: unstartableCrewNS, Name: resumeRAGSourceName(unstartableCrew)}}
}

func (f *crewResumeFixture) sync() { f.r.syncCrewResumes(context.Background(), f.coord) }

func (f *crewResumeFixture) exists() bool {
	return f.cl.Get(context.Background(), f.key, &kubemootv1alpha1.RAGSource{}) == nil
}

func TestACrewCreatedAfterItsCoordinatorGetsAResumeIndex(t *testing.T) {
	f := newCrewResumeFixture(t)
	f.sync()
	if f.exists() {
		t.Fatal("a crew with no Crew resource got a resume index")
	}
	// The Crew appears: the Agent controller's watch passes the event and enqueues the namespace's Agents, the
	// coordinator among them.
	if err := f.cl.Create(context.Background(), f.crew); err != nil {
		t.Fatal(err)
	}
	if !crewAgentWiringChanged().Create(event.CreateEvent{Object: f.crew}) || !enqueuesAgent(t, f.cl, f.crew, f.coord.Name) {
		t.Error("the creation of a Crew does not reach the coordinator of its namespace")
	}
	f.sync()
	if !f.exists() {
		t.Fatal("the Crew now exists but the crew got no resume index")
	}
}

func TestACrewThatIsDeletedLosesItsResumeIndex(t *testing.T) {
	f := newCrewResumeFixture(t)
	ctx := context.Background()
	if err := f.cl.Create(ctx, f.crew); err != nil {
		t.Fatal(err)
	}
	f.sync()
	made := &kubemootv1alpha1.RAGSource{}
	if err := f.cl.Get(ctx, f.key, made); err != nil || !metav1.IsControlledBy(made, f.coord) {
		t.Fatalf("the resume RAGSource must exist and be controlled by its coordinator: %v %+v", err, made.OwnerReferences)
	}
	if err := f.cl.Delete(ctx, f.crew); err != nil {
		t.Fatal(err)
	}
	if !crewAgentWiringChanged().Delete(event.DeleteEvent{Object: f.crew}) || !enqueuesAgent(t, f.cl, f.crew, f.coord.Name) {
		t.Error("the deletion of a Crew does not reach the coordinator")
	}
	f.sync()
	if f.exists() {
		t.Error("the Crew is gone but its resume index remains")
	}
}

func enqueuesAgent(t *testing.T, cl client.Client, crew *kubemootv1alpha1.Crew, agent string) bool {
	t.Helper()
	for _, req := range namespaceAgentRequests[*kubemootv1alpha1.Crew](context.Background(), cl, "Crew", crew) {
		if req.Name == agent && req.Namespace == crew.Namespace {
			return true
		}
	}
	return false
}
