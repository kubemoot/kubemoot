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
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// A permanently failing indexing job must not become a new Job every minute. After each failure
// the operator waits twice as long as after the one before, up to a cap, and says why the job
// failed on the RAGSource. The wait ends early when something that could change the outcome has
// changed: the RAGSource's spec or the indexer image. Nothing is a timer that decides what happens;
// the recorded failure and the current state do, and the time only says when to look again.
const (
	// maxIndexRetryBackoff is the longest wait between attempts.
	maxIndexRetryBackoff = 30 * time.Minute
	// maxFailureReasonLength bounds the reason copied into the status.
	maxFailureReasonLength = 300
)

// indexRetryBackoff is the wait after the count-th failure in a row: the base wait, doubled for
// each earlier failure, never longer than the cap.
func indexRetryBackoff(count int32) time.Duration {
	wait := retryAfterBuildFailure
	for i := int32(1); i < count; i++ {
		wait *= 2
		if wait >= maxIndexRetryBackoff {
			return maxIndexRetryBackoff
		}
	}
	return wait
}

// recordIndexFailure adds one failed job to the RAGSource's run of failures and says when the next
// attempt may start.
func recordIndexFailure(rs *kubemootv1alpha1.RAGSource, reason, image string, now time.Time) time.Duration {
	count := int32(1)
	if f := rs.Status.IndexFailures; f != nil && f.Generation == rs.Generation && f.IndexerImage == image {
		count = f.Count + 1
	}
	wait := indexRetryBackoff(count)
	rs.Status.IndexFailures = &kubemootv1alpha1.IndexFailures{
		Count: count, LastTime: metav1.NewTime(now), Reason: reason,
		RetryAfter: metav1.NewTime(now.Add(wait)), Generation: rs.Generation, IndexerImage: image,
	}
	return wait
}

// indexRetryWait is how long the next job must still wait: zero when there is no recorded failure,
// when the spec or the indexer image is not the one the jobs failed with, or when the wait is over.
func indexRetryWait(rs *kubemootv1alpha1.RAGSource, image string, now time.Time) time.Duration {
	f := rs.Status.IndexFailures
	if f == nil || f.Generation != rs.Generation || f.IndexerImage != image {
		return 0
	}
	if wait := f.RetryAfter.Sub(now); wait > 0 {
		return wait
	}
	return 0
}

// holdForFailureBackoff holds a new job while the wait after the failures is not over, and
// reports the reconcile's result: look again when it is.
func (r *RAGSourceReconciler) holdForFailureBackoff(rs *kubemootv1alpha1.RAGSource) (ctrl.Result, bool) {
	wait := indexRetryWait(rs, r.getIndexerImage(rs), time.Now())
	if wait <= 0 {
		return ctrl.Result{}, false
	}
	return ctrl.Result{RequeueAfter: wait}, true
}

// noteIndexFailure adds a failed or discarded build to the run of failures and returns the wait
// before the next attempt.
func (r *RAGSourceReconciler) noteIndexFailure(rs *kubemootv1alpha1.RAGSource, reason string) time.Duration {
	return recordIndexFailure(rs, reason, r.getIndexerImage(rs), time.Now())
}

// failureMessage is the status message of a failed indexing job.
func failureMessage(f *kubemootv1alpha1.IndexFailures, wait time.Duration) string {
	return fmt.Sprintf("Indexing job failed (%d in a row): %s; the next attempt is in %s",
		f.Count, f.Reason, wait.Round(time.Second))
}

// indexJobFailureReason is why a job failed, in one line: the indexer's own error from the last log
// lines Kubernetes kept in the pod's termination message (the indexer container falls back to its
// logs on error), else the job's condition message.
func (r *RAGSourceReconciler) indexJobFailureReason(ctx context.Context, rs *kubemootv1alpha1.RAGSource, jobName, conditionMessage string) string {
	if jobName != "" {
		var pods corev1.PodList
		if err := r.List(ctx, &pods, client.InNamespace(rs.Namespace),
			client.MatchingLabels{labelRAGSource: rs.Name, labelComponent: componentIndexer}); err == nil {
			for i := range pods.Items {
				if pods.Items[i].Labels["job-name"] != jobName && pods.Items[i].Labels["batch.kubernetes.io/job-name"] != jobName {
					continue
				}
				if line := errorLine(terminationMessage(&pods.Items[i])); line != "" {
					return line
				}
			}
		}
	}
	return truncateReason(conditionMessage)
}

// terminationMessage is what the pod's failed container said as it ended: the reason the indexer
// wrote to its termination log, or the last lines of its log when it wrote none.
func terminationMessage(pod *corev1.Pod) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if t := cs.State.Terminated; t != nil && t.Message != "" {
			return t.Message
		}
		if t := cs.LastTerminationState.Terminated; t != nil && t.Message != "" {
			return t.Message
		}
	}
	return ""
}

// errorLine picks the line of a log tail that names the failure: the last "Caused by:" (the root
// cause), else the first line that names an exception or an error. A tail with neither has no
// cause in it (the JVM's exit output, native memory tracking, is the last thing it writes), and
// the caller uses the Job's own message instead of a line that is not a reason.
func errorLine(tail string) string {
	var lines []string
	for _, l := range strings.Split(tail, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "Caused by:") {
			return truncateReason(lines[i])
		}
	}
	for _, l := range lines {
		if strings.Contains(l, "Exception") || strings.Contains(l, "Error") {
			return truncateReason(l)
		}
	}
	return ""
}

// truncateReason cuts a reason to maxFailureReasonLength characters, on a character boundary so a
// multi-byte character is never split.
func truncateReason(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxFailureReasonLength {
		return s
	}
	return string([]rune(s)[:maxFailureReasonLength]) + "..."
}
