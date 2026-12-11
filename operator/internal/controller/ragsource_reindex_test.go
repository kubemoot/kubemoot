package controller

import (
	"context"
	"strconv"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	reindexNS      = "hello"
	reindexSource  = "crew-hello-resumes"
	reindexOldJob  = "crew-hello-resumes-indexer-old"
	reindexOldHash = "sha256:old"
)

// reindexFixture is a resume RAGSource whose spec moved to generation 3 (a new content hash) while its
// indexer Job, built from generation 2, finished and has not been read yet.
func reindexFixture(t *testing.T, failFirstStatusUpdate bool) (*RAGSourceReconciler, client.Client, *kubemootv1alpha1.EmbeddingModel, *int) {
	t.Helper()
	em := &kubemootv1alpha1.EmbeddingModel{
		ObjectMeta: metav1.ObjectMeta{Name: FallbackEmbeddingModel, Namespace: reindexNS},
		Spec:       kubemootv1alpha1.EmbeddingModelSpec{Model: embedTestModel},
	}
	rag := &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: reindexSource, Namespace: reindexNS, Generation: 3},
		Spec: kubemootv1alpha1.RAGSourceSpec{Source: kubemootv1alpha1.SourceConfig{
			Type:   kubemootv1alpha1.RAGSourceTypeNatsKV,
			NatsKV: &kubemootv1alpha1.NatsKVSource{Bucket: "b", Key: "k", ContentHash: "c0b2be0499b7"},
		}},
		Status: kubemootv1alpha1.RAGSourceStatus{
			Phase: phaseIndexing, LastJobName: reindexOldJob, ObservedGeneration: 1,
			IndexingStats: &kubemootv1alpha1.IndexingStats{DocumentCount: 1},
		},
	}
	old := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: reindexOldJob, Namespace: reindexNS,
			Labels: map[string]string{labelRAGSource: reindexSource},
			Annotations: map[string]string{
				annotationJobGeneration: "2", annotationJobStatus: jobStatusIndexed,
				annotationJobChecksum: reindexOldHash, annotationJobDocuments: "1", annotationJobChunks: "1",
			},
		},
		Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}},
	}
	conflicts := 0
	b := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(rag, em, old).WithStatusSubresource(rag)
	b = b.WithInterceptorFuncs(interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
		if _, ok := obj.(*kubemootv1alpha1.RAGSource); ok && failFirstStatusUpdate && conflicts == 0 {
			conflicts++
			return apierrors.NewConflict(schema.GroupResource{Group: "ai.kubemoot.ai", Resource: "ragsources"}, reindexSource, nil)
		}
		return c.SubResource(sub).Update(ctx, obj, opts...)
	}})
	c := b.Build()
	return &RAGSourceReconciler{Client: c, Scheme: c.Scheme(), ConfigCache: NewConfigCache()}, c, em, &conflicts
}

func reindexGet(t *testing.T, c client.Client) *kubemootv1alpha1.RAGSource {
	t.Helper()
	rs := &kubemootv1alpha1.RAGSource{}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: reindexNS, Name: reindexSource}, rs); err != nil {
		t.Fatalf("get RAGSource: %v", err)
	}
	return rs
}

func reindexJobs(t *testing.T, c client.Client) []batchv1.Job {
	t.Helper()
	list := &batchv1.JobList{}
	if err := c.List(context.Background(), list, client.InNamespace(reindexNS)); err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	return list.Items
}

func reindexReconcile(t *testing.T, r *RAGSourceReconciler, c client.Client, em *kubemootv1alpha1.EmbeddingModel) {
	t.Helper()
	if _, err := r.reconcileIndexingState(context.Background(), reindexGet(t, c), em); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}

// reindexNewJob is the Job that is not the finished one, or nil.
func reindexNewJob(t *testing.T, c client.Client) *batchv1.Job {
	t.Helper()
	for _, j := range reindexJobs(t, c) {
		if j.Name != reindexOldJob {
			return j.DeepCopy()
		}
	}
	return nil
}

// reindexExpect fails the test unless the RAGSource has the given readiness, phase and observed generation.
func reindexExpect(t *testing.T, c client.Client, ready bool, phase string, observed int64) {
	t.Helper()
	rs := reindexGet(t, c)
	if rs.Status.Ready != ready || rs.Status.Phase != phase || rs.Status.ObservedGeneration != observed {
		t.Fatalf("status = ready %v phase %s observed %d; want ready %v phase %s observed %d",
			rs.Status.Ready, rs.Status.Phase, rs.Status.ObservedGeneration, ready, phase, observed)
	}
}

// A content hash that changed while the indexer ran must not be recorded as indexed: the finished Job
// built generation 2, so the RAGSource is not Ready, a new Job starts for generation 3, and Ready comes
// only when that Job completes.
func TestChangedContentHashAfterCompletedJobStartsNewJob(t *testing.T) {
	r, c, em, _ := reindexFixture(t, false)

	reindexReconcile(t, r, c, em) // reads the old Job's result
	reindexExpect(t, c, false, phasePending, 2)

	reindexReconcile(t, r, c, em) // the changed hash starts a run
	fresh := reindexNewJob(t, c)
	if fresh == nil {
		t.Fatal("want a second Job for the new content hash")
	}
	// Again, with the new Job still active: no third Job, no spin, still Indexing.
	for range 2 {
		reindexReconcile(t, r, c, em)
		if n := len(reindexJobs(t, c)); n != 2 {
			t.Fatalf("want exactly 2 Jobs while the new one runs, got %d", n)
		}
	}
	if got := fresh.Annotations[annotationJobGeneration]; got != "3" {
		t.Fatalf("new Job generation annotation = %q, want 3", got)
	}
	reindexExpect(t, c, false, phaseIndexing, 2)

	fresh.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	if err := c.Status().Update(context.Background(), fresh); err != nil {
		t.Fatalf("complete the new Job: %v", err)
	}
	reindexReconcile(t, r, c, em)
	reindexExpect(t, c, true, phaseReady, 3)
}

// A status update that conflicts must not change what is recorded: the retry reads the same finished
// Job, which still vouches for generation 2 only.
func TestStatusUpdateConflictDoesNotStampCurrentGeneration(t *testing.T) {
	r, c, em, conflicts := reindexFixture(t, true)

	if _, err := r.reconcileIndexingState(context.Background(), reindexGet(t, c), em); err == nil {
		t.Fatal("the conflicting status update must return its error so the reconcile retries")
	}
	if *conflicts != 1 {
		t.Fatalf("the status update did not conflict (conflicts=%d)", *conflicts)
	}
	if rs := reindexGet(t, c); rs.Status.ObservedGeneration != 1 || rs.Status.Ready {
		t.Fatalf("a failed status update leaves the status as it was: observed=%d ready=%v", rs.Status.ObservedGeneration, rs.Status.Ready)
	}

	reindexReconcile(t, r, c, em) // the retry
	rs := reindexGet(t, c)
	if rs.Status.ObservedGeneration != 2 || rs.Status.Ready {
		t.Fatalf("the retry must record generation 2 (the Job's), not 3: observed=%d ready=%v", rs.Status.ObservedGeneration, rs.Status.Ready)
	}
	reindexReconcile(t, r, c, em)
	if n := len(reindexJobs(t, c)); n != 2 {
		t.Fatalf("the retry must lead to a new Job, got %d Jobs", n)
	}
}

// A Job that finished for the current generation makes the source Ready.
func TestSettleBuiltCurrentGenerationIsReady(t *testing.T) {
	r, c, _, _ := reindexFixture(t, false)
	rs := reindexGet(t, c)
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{annotationJobGeneration: strconv.Itoa(int(rs.Generation))}}}
	if _, err := r.settleBuilt(context.Background(), rs, job, "done"); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if got := reindexGet(t, c); !got.Status.Ready || got.Status.ObservedGeneration != 3 {
		t.Fatalf("current generation is Ready: ready=%v observed=%d", got.Status.Ready, got.Status.ObservedGeneration)
	}
}

// A Job without the annotation (made by an earlier operator) is taken to match the current generation.
func TestJobGenerationWithoutAnnotation(t *testing.T) {
	rs := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Generation: 7}}
	for _, ann := range []map[string]string{nil, {annotationJobGeneration: "junk"}} {
		if got := jobGeneration(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Annotations: ann}}, rs); got != 7 {
			t.Errorf("annotations %v: generation = %d, want 7", ann, got)
		}
	}
}

// A run the indexer skipped as unchanged vouches for its own generation only: on a source that moved on
// it is Pending at that generation, and the next reconcile starts a new Job.
func TestSkippedRunOnMovedOnSourceIndexesAgain(t *testing.T) {
	r, c, em, _ := reindexFixture(t, false)
	old := &batchv1.Job{}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: reindexNS, Name: reindexOldJob}, old); err != nil {
		t.Fatalf("get Job: %v", err)
	}
	old.Annotations[annotationJobStatus] = "unchanged"
	if err := c.Update(context.Background(), old); err != nil {
		t.Fatalf("annotate Job: %v", err)
	}

	reindexReconcile(t, r, c, em)
	reindexExpect(t, c, false, phasePending, 2)
	reindexReconcile(t, r, c, em)
	if reindexNewJob(t, c) == nil {
		t.Fatal("the moved-on source must start a new Job after a skipped run")
	}
}
