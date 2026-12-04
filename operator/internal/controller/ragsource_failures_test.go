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
	"unicode/utf8"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const failureImage = "indexer:1"

func TestIndexRetryBackoffDoublesToACap(t *testing.T) {
	for _, tc := range []struct {
		count int32
		want  time.Duration
	}{
		{0, time.Minute}, {1, time.Minute}, {2, 2 * time.Minute}, {3, 4 * time.Minute}, {4, 8 * time.Minute},
		{5, 16 * time.Minute}, {6, maxIndexRetryBackoff}, {7, maxIndexRetryBackoff}, {1000, maxIndexRetryBackoff},
	} {
		if got := indexRetryBackoff(tc.count); got != tc.want {
			t.Errorf("after %d failures: %v, want %v", tc.count, got, tc.want)
		}
	}
}

func TestRecordIndexFailureCountsARunAndRestartsItWhenTheSpecOrImageChanged(t *testing.T) {
	rs := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Generation: 2}}
	now := time.Now()
	if wait := recordIndexFailure(rs, testFailureMessage, failureImage, now); wait != time.Minute || rs.Status.IndexFailures.Count != 1 {
		t.Fatalf("first failure: wait %v count %d", wait, rs.Status.IndexFailures.Count)
	}
	if wait := recordIndexFailure(rs, testFailureMessage, failureImage, now); wait != 2*time.Minute || rs.Status.IndexFailures.Count != 2 {
		t.Fatalf("second failure: wait %v count %d", wait, rs.Status.IndexFailures.Count)
	}
	rs.Generation = 3 // the spec changed: a new run
	if recordIndexFailure(rs, testFailureMessage, failureImage, now); rs.Status.IndexFailures.Count != 1 {
		t.Errorf("a failure under a new spec must start a new run, count = %d", rs.Status.IndexFailures.Count)
	}
	recordIndexFailure(rs, testFailureMessage, failureImage, now)
	if recordIndexFailure(rs, testFailureMessage, "indexer:2", now); rs.Status.IndexFailures.Count != 1 {
		t.Errorf("a failure with a new image must start a new run, count = %d", rs.Status.IndexFailures.Count)
	}
	if rs.Status.IndexFailures.Reason != testFailureMessage {
		t.Errorf("reason = %q", rs.Status.IndexFailures.Reason)
	}
}

func TestIndexRetryWaitEndsWhenTheWaitIsOverOrTheSpecOrImageChanged(t *testing.T) {
	rs := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Generation: 1}}
	now := time.Now()
	if indexRetryWait(rs, failureImage, now) != 0 {
		t.Error("no failure recorded: no wait")
	}
	recordIndexFailure(rs, "x", failureImage, now)
	if w := indexRetryWait(rs, failureImage, now.Add(20*time.Second)); w != 40*time.Second {
		t.Errorf("wait = %v, want 40s left", w)
	}
	if indexRetryWait(rs, failureImage, now.Add(time.Minute)) != 0 {
		t.Error("the wait is over after the backoff")
	}
	if indexRetryWait(rs, "indexer:2", now) != 0 {
		t.Error("a new indexer image is tried at once")
	}
	rs.Generation = 2
	if indexRetryWait(rs, failureImage, now) != 0 {
		t.Error("a changed spec is tried at once")
	}
}

func TestErrorLinePicksTheRootCause(t *testing.T) {
	tail := "2026-12-04 [INFO] starting\n[ERROR] Indexing failed\norg.springframework.jdbc.BadSqlGrammarException: StatementCallback\nCaused by: org.postgresql.util.PSQLException: ERROR: permission denied for database vectors\n\tat x\nCaused by: java.io.IOException: not this one\n"
	if got := errorLine(tail); got != "Caused by: java.io.IOException: not this one" {
		t.Errorf("got %q, want the last Caused by", got)
	}
	if got := errorLine("starting\nBadSqlGrammarException: bad\nat x"); got != "BadSqlGrammarException: bad" {
		t.Errorf("got %q, want the exception line", got)
	}
	if got := errorLine("one\ntwo\n"); got != "" {
		t.Errorf("got %q, want none: a tail with no error in it has no reason", got)
	}
	if errorLine("  \n\n") != "" {
		t.Error("an empty tail has no error line")
	}
	if got := errorLine("Exception: " + strings.Repeat("x", 1000)); len(got) != maxFailureReasonLength+3 {
		t.Errorf("a long line must be cut to %d, got %d", maxFailureReasonLength, len(got))
	}
}

func failedIndexJob(name string) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: rbacTestNS, Labels: map[string]string{labelRAGSource: npDocs}},
		Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{
			Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded", Message: "Job has reached the specified backoff limit",
		}}},
	}
}

func failedIndexPod(job, message string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: job + "-pod", Namespace: rbacTestNS,
			Labels: map[string]string{labelRAGSource: npDocs, labelComponent: componentIndexer, "job-name": job}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: componentIndexer, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Message: message}},
		}}},
	}
}

func neverIndexedGitSource() *kubemootv1alpha1.RAGSource {
	return &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: npDocs, Namespace: rbacTestNS, Generation: 1},
		Spec: kubemootv1alpha1.RAGSourceSpec{Source: kubemootv1alpha1.SourceConfig{
			Type: kubemootv1alpha1.RAGSourceTypeGit, Git: &kubemootv1alpha1.GitSource{URL: searchTestRepo},
		}},
	}
}

func countJobs(t *testing.T, r *RAGSourceReconciler) int {
	t.Helper()
	var jobs batchv1.JobList
	if err := r.List(context.Background(), &jobs); err != nil {
		t.Fatal(err)
	}
	return len(jobs.Items)
}

// failingFixture is a never-indexed RAGSource whose jobs the test makes fail.
type failingFixture struct {
	t   *testing.T
	r   *RAGSourceReconciler
	rag *kubemootv1alpha1.RAGSource
	em  *kubemootv1alpha1.EmbeddingModel
}

func newFailingFixture(t *testing.T) *failingFixture {
	t.Helper()
	em := &kubemootv1alpha1.EmbeddingModel{
		ObjectMeta: metav1.ObjectMeta{Name: FallbackEmbeddingModel, Namespace: rbacTestNS},
		Spec:       kubemootv1alpha1.EmbeddingModelSpec{Model: embedTestModel},
	}
	rag := neverIndexedGitSource()
	c := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(rag, em).WithStatusSubresource(rag).Build()
	return &failingFixture{t: t, rag: rag, em: em, r: &RAGSourceReconciler{Client: c, Scheme: c.Scheme(), ConfigCache: NewConfigCache()}}
}

// reconcile runs the indexing reconcile and returns its result.
func (f *failingFixture) reconcile() ctrl.Result {
	f.t.Helper()
	res, err := f.r.reconcileIndexingState(context.Background(), f.rag, f.em)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

// fail turns the job the controller started into a failed one, with a pod that says podMessage
// (none when empty), and lets the controller see it.
func (f *failingFixture) fail(podMessage string) ctrl.Result {
	f.t.Helper()
	ctx := context.Background()
	name := f.rag.Status.LastJobName
	if err := f.r.Delete(ctx, &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: rbacTestNS}}); err != nil {
		f.t.Fatal(err)
	}
	if err := f.r.Create(ctx, failedIndexJob(name)); err != nil {
		f.t.Fatal(err)
	}
	if podMessage != "" {
		if err := f.r.Create(ctx, failedIndexPod(name, podMessage)); err != nil {
			f.t.Fatal(err)
		}
	}
	res, err := f.r.checkJobStatus(ctx, f.rag, f.em)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func TestAFailedIndexJobSaysWhyAndTheNextOneWaits(t *testing.T) {
	f := newFailingFixture(t)
	f.reconcile()
	if countJobs(t, f.r) != 1 {
		t.Fatalf("want the first job started, have %d", countJobs(t, f.r))
	}
	res := f.fail("[ERROR] Indexing failed\nCaused by: org.postgresql.util.PSQLException: ERROR: permission denied for database vectors\n")
	fl := f.rag.Status.IndexFailures
	if fl == nil || fl.Count != 1 || res.RequeueAfter != time.Minute {
		t.Fatalf("failures = %+v, requeue %v, want one failure and a minute", fl, res.RequeueAfter)
	}
	if !strings.Contains(fl.Reason, "permission denied for database vectors") || !strings.Contains(f.rag.Status.Message, "permission denied for database vectors") {
		t.Errorf("the reason must be the indexer's own error: %q / %q", fl.Reason, f.rag.Status.Message)
	}
	before := countJobs(t, f.r)
	held := f.reconcile()
	if countJobs(t, f.r) != before || held.RequeueAfter <= 0 || held.RequeueAfter > time.Minute {
		t.Fatalf("held reconcile: jobs %d -> %d, requeue %v: want none started and a look again within the wait", before, countJobs(t, f.r), held.RequeueAfter)
	}
}

func TestTheWaitDoublesWithEachFailureAndTheJobMessageIsTheFallbackReason(t *testing.T) {
	f := newFailingFixture(t)
	f.reconcile()
	f.fail("")
	first := f.rag.Status.LastJobName
	f.rag.Status.IndexFailures.RetryAfter = metav1.NewTime(time.Now().Add(-time.Second)) // the wait is over
	f.reconcile()
	if f.rag.Status.LastJobName == first {
		t.Fatalf("the next attempt must start a new job, still %q", first)
	}
	res := f.fail("")
	if f.rag.Status.IndexFailures.Count != 2 || res.RequeueAfter != 2*time.Minute {
		t.Errorf("second failure: count %d requeue %v, want 2 and two minutes", f.rag.Status.IndexFailures.Count, res.RequeueAfter)
	}
	if !strings.Contains(f.rag.Status.IndexFailures.Reason, "backoff limit") {
		t.Errorf("reason = %q, want the job's message when no pod said more", f.rag.Status.IndexFailures.Reason)
	}
}

func TestAChangedSpecOrIndexerImageEndsTheWait(t *testing.T) {
	em := &kubemootv1alpha1.EmbeddingModel{
		ObjectMeta: metav1.ObjectMeta{Name: FallbackEmbeddingModel, Namespace: rbacTestNS},
		Spec:       kubemootv1alpha1.EmbeddingModelSpec{Model: embedTestModel},
	}
	rag := neverIndexedGitSource()
	c := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(rag, em).WithStatusSubresource(rag).Build()
	r := &RAGSourceReconciler{Client: c, Scheme: c.Scheme(), ConfigCache: NewConfigCache()}
	recordIndexFailure(rag, testFailureMessage, r.getIndexerImage(rag), time.Now())
	if _, held := r.holdForFailureBackoff(rag); !held {
		t.Fatal("a fresh failure must hold the next job")
	}
	rag.Generation++ // the person fixed the spec
	if _, held := r.holdForFailureBackoff(rag); held {
		t.Error("a changed spec must end the wait")
	}
	rag.Generation--
	rag.Status.IndexFailures.IndexerImage = "an-older-indexer"
	if _, held := r.holdForFailureBackoff(rag); held {
		t.Error("a new indexer image must end the wait")
	}
}

func TestASuccessfulJobEndsTheRunOfFailures(t *testing.T) {
	ctx := context.Background()
	em := &kubemootv1alpha1.EmbeddingModel{
		ObjectMeta: metav1.ObjectMeta{Name: FallbackEmbeddingModel, Namespace: rbacTestNS},
		Spec:       kubemootv1alpha1.EmbeddingModelSpec{Model: embedTestModel},
	}
	rag := neverIndexedGitSource()
	c := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(rag, em).WithStatusSubresource(rag).Build()
	r := &RAGSourceReconciler{Client: c, Scheme: c.Scheme(), ConfigCache: NewConfigCache()}
	recordIndexFailure(rag, testFailureMessage, r.getIndexerImage(rag), time.Now())
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "docs-indexer-ok", Namespace: rbacTestNS, Annotations: map[string]string{
		annotationJobStatus: jobStatusIndexed, annotationJobDocuments: "3", annotationJobChunks: "9", annotationJobChecksum: "sha256:x",
	}}}
	if _, err := r.handleJobSuccess(ctx, rag, em, job); err != nil {
		t.Fatal(err)
	}
	if rag.Status.IndexFailures != nil {
		t.Errorf("a successful job must end the run of failures: %+v", rag.Status.IndexFailures)
	}
}

func TestTheIndexerContainerKeepsItsLastLogLinesWhenItFails(t *testing.T) {
	r := &RAGSourceReconciler{Client: rbacTestClient(t), ConfigCache: NewConfigCache()}
	em := &kubemootv1alpha1.EmbeddingModel{ObjectMeta: metav1.ObjectMeta{Name: FallbackEmbeddingModel, Namespace: rbacTestNS}}
	job := r.buildIndexingJob(neverIndexedGitSource(), em, "docs-indexer-1")
	got := job.Spec.Template.Spec.Containers[0].TerminationMessagePolicy
	if got != corev1.TerminationMessageFallbackToLogsOnError {
		t.Errorf("termination message policy = %q, want the logs on error, which is where the failure reason is read", got)
	}
}

func TestTruncateReasonCutsOnACharacterBoundary(t *testing.T) {
	long := strings.Repeat("\u00e9", maxFailureReasonLength+10) // two bytes each
	got := truncateReason(long)
	if !utf8.ValidString(got) {
		t.Fatalf("the cut split a character: %q", got)
	}
	if want := strings.Repeat("\u00e9", maxFailureReasonLength) + "..."; got != want {
		t.Errorf("got %d characters, want %d plus the ellipsis", utf8.RuneCountInString(got), maxFailureReasonLength)
	}
	if short := "short reason"; truncateReason("  "+short+"  ") != short {
		t.Error("a short reason is only trimmed")
	}
}

func TestAnUnchangedNewCollectionBacksOffLikeAFailure(t *testing.T) {
	h := newIndexHarness(t, idxNewServer, idxNewURL, 768)
	h.reconcile()
	name := h.jobs(componentIndexer)[0].Name
	finishJobAnnotated(h, name, "unchanged")
	h.reconcile()
	f := h.rag.Status.IndexFailures
	if f == nil || f.Count != 1 || !strings.Contains(f.Reason, "unchanged") {
		t.Fatalf("failures = %+v, want the unchanged new collection counted as a failure", f)
	}
	h.reconcile()
	if len(h.jobs(componentIndexer)) != 1 {
		t.Errorf("jobs = %d, want the next build to wait", len(h.jobs(componentIndexer)))
	}
}

// finishJobAnnotated completes a build Job that reports the given status annotation.
func finishJobAnnotated(h *indexHarness, name, status string) {
	h.t.Helper()
	job := &batchv1.Job{}
	if err := h.c.Get(context.Background(), client.ObjectKey{Namespace: idxNS, Name: name}, job); err != nil {
		h.t.Fatal(err)
	}
	job.Annotations = map[string]string{annotationJobStatus: status}
	if err := h.c.Update(context.Background(), job); err != nil {
		h.t.Fatal(err)
	}
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	if err := h.c.Status().Update(context.Background(), job); err != nil {
		h.t.Fatal(err)
	}
}

func TestDiscardedBuildsBackOffTooWhenTheModelKeepsChanging(t *testing.T) {
	f := newFailingFixture(t)
	ctx := context.Background()
	for i, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		res, err := f.r.discardBuild(ctx, f.rag, "the embedding model changed")
		if err != nil || res.RequeueAfter != want {
			t.Fatalf("discard %d: requeue %v (%v), want %v", i+1, res.RequeueAfter, err, want)
		}
		if f.rag.Status.IndexFailures.Count != int32(i+1) {
			t.Fatalf("discard %d counted %d", i+1, f.rag.Status.IndexFailures.Count)
		}
	}
}

const nmtTail = `Native Memory Tracking:

(Omitting categories weighting less than 1KB)

Total: reserved=2713293KB, committed=640521KB
       malloc: 33493KB #86193
       mmap:   reserved=2679800KB, committed=607028KB

-                 Java Heap (reserved=1048576KB, committed=262144KB)
                            (mmap: reserved=1048576KB, committed=262144KB)
-                Object Monitors (reserved=0KB, committed=0KB)
                            (malloc=1KB #5)
`

// The JVM's exit output is not the reason a job failed.
func TestNativeMemoryTrackingOutputIsNotTheFailureReason(t *testing.T) {
	if got := errorLine(nmtTail); got != "" {
		t.Fatalf("the exit output of the JVM was taken for a reason: %q", got)
	}
	f := newFailingFixture(t)
	f.reconcile()
	f.fail(nmtTail)
	if got := f.rag.Status.IndexFailures.Reason; strings.Contains(got, "malloc") || strings.Contains(got, "Object Monitors") || !strings.Contains(got, "backoff limit") {
		t.Errorf("reason = %q, want the job's own message when the pod only left JVM output", got)
	}
}

// The reason the indexer wrote to its termination log is the whole message, and wins over anything else.
func TestTheIndexersOwnReasonIsWhatIsRecorded(t *testing.T) {
	f := newFailingFixture(t)
	f.reconcile()
	f.fail("Error creating bean 'pgVectorStore' - SQLException: ERROR: permission denied for database vectors")
	if got := f.rag.Status.IndexFailures.Reason; !strings.Contains(got, "permission denied for database vectors") {
		t.Errorf("reason = %q, want the indexer's own", got)
	}
	// A log tail that has the cause before the JVM's output still gives the cause.
	g := newFailingFixture(t)
	g.reconcile()
	g.fail("[ERROR] Indexing failed\nCaused by: java.net.ConnectException: connection refused\n" + nmtTail)
	if got := g.rag.Status.IndexFailures.Reason; got != "Caused by: java.net.ConnectException: connection refused" {
		t.Errorf("reason = %q, want the cause and not the output after it", got)
	}
}
