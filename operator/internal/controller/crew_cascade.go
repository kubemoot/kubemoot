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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

// adoptCrewAgents adds the Crew as a non-controlling owner of each member Agent
// so Kubernetes garbage collection removes the Agents when the Crew goes away.
// The reference is additive: it never replaces another owner and does not alter
// any field a Helm release or Flux manifest manages.
func (r *CrewReconciler) adoptCrewAgents(ctx context.Context, crew *kubemootv1alpha1.Crew, agents []kubemootv1alpha1.Agent) {
	log := logf.FromContext(ctx)
	for i := range agents {
		agent := &agents[i]
		if !agent.DeletionTimestamp.IsZero() || hasOwnerUID(agent, crew) {
			continue
		}
		base := agent.DeepCopy()
		if err := controllerutil.SetOwnerReference(crew, agent, r.Scheme); err != nil {
			log.Error(err, "Failed to build owner reference", "agent", agent.Name)
			continue
		}
		if err := r.Patch(ctx, agent, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil && !errors.IsNotFound(err) {
			log.Error(err, "Failed to set Crew owner reference on Agent", "agent", agent.Name)
		}
	}
}

func hasOwnerUID(agent *kubemootv1alpha1.Agent, crew *kubemootv1alpha1.Crew) bool {
	for _, ref := range agent.OwnerReferences {
		if ref.UID == crew.UID {
			return true
		}
	}
	return false
}

// listCrewAgents lists the Agents in the Crew's namespace that carry the Crew's label.
func (r *CrewReconciler) listCrewAgents(ctx context.Context, crew *kubemootv1alpha1.Crew) (kubemootv1alpha1.AgentList, error) {
	var agents kubemootv1alpha1.AgentList
	err := r.List(ctx, &agents, client.InNamespace(crew.Namespace), client.MatchingLabels{labelCrew: crew.Name})
	return agents, err
}

// deleteCrewAgents deletes every Agent in the Crew's namespace that carries the
// Crew's label, which covers Agents created before the owner reference existed.
// Agents of other crews and Agents without the label are never listed. A List or
// Delete failure is returned so the caller keeps the finalizer and retries.
func (r *CrewReconciler) deleteCrewAgents(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	agents, err := r.listCrewAgents(ctx, crew)
	if err != nil {
		return err
	}
	var errs []error
	for i := range agents.Items {
		if err := r.Delete(ctx, &agents.Items[i]); err != nil && !errors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("delete agent %s: %w", agents.Items[i].Name, err))
		}
	}
	return utilerrors.NewAggregate(errs)
}

// crewAssetRemover removes a deleted crew's streams, buckets and consumers (so tests can substitute a fake).
type crewAssetRemover interface {
	RemoveCrewAssets(ctx context.Context, namespace, crew string) error
}

// removeCrewAssets removes everything the crew kept on the bus: its discussion, coordinator log and
// request streams, and its memory, conversations, state, resumes, schedules, workspace and fitness
// buckets. They are the crew's own, in its namespace's account, so nothing of another crew, or of a
// crew of the same name in another namespace, is touched. A failure is returned so the finalizer
// keeps the Crew and retries.
func (r *CrewReconciler) removeCrewAssets(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	var rm crewAssetRemover
	switch {
	case r.assets != nil:
		rm = r.assets
	case r.NATS.Configured():
		rm = r.NATS
	default:
		return nil
	}
	err := rm.RemoveCrewAssets(ctx, crew.Namespace, crew.Name)
	if err = forgiveEmptyAccount(ctx, r.Accounts, crew.Namespace, err); err != nil {
		return err
	}
	logf.FromContext(ctx).Info("Removed the crew's streams and buckets on deletion", "crew", crew.Name)
	return nil
}

// AccountStorage says whether a namespace's bus account never had JetStream.
type AccountStorage interface {
	NeverHadStorage(ctx context.Context, namespace string) (bool, error)
}

// forgiveEmptyAccount is the error of a removal from a namespace's account, or nil when there was nothing to remove: the
// server says, or is silent as if, the account has no JetStream, and the account never had it. An account that did may
// hold data, so a silent server is waited for.
func forgiveEmptyAccount(ctx context.Context, accounts AccountStorage, namespace string, removal error) error {
	if accounts == nil || !natsaccounts.NoJetStream(removal) {
		return removal
	}
	never, err := accounts.NeverHadStorage(ctx, namespace)
	if never && err == nil {
		return nil
	}
	return utilerrors.NewAggregate([]error{removal, err})
}

// recordDeletionFailure puts a failed deletion cleanup on the Crew as a Warning event.
func (r *CrewReconciler) recordDeletionFailure(crew *kubemootv1alpha1.Crew, err error) {
	if r.Recorder != nil {
		r.Recorder.Eventf(crew, nil, corev1.EventTypeWarning, "DiscussionPurgeFailed", "Delete", "Removing discussion state from NATS failed, will retry: %v", err)
	}
}

// CrewRetirement is the store's part of a crew's retirement.
type CrewRetirement interface {
	// Namespace is the Moot's namespace the store serves.
	Namespace() string
	// Promote moves the crew's facts to the Moot's memory and returns how many moved.
	Promote(ctx context.Context, crew string) (int, error)
	// EraseCrew forgets what is left of the crew's scope.
	EraseCrew(ctx context.Context, crew string) error
}

// mootEnding says why the Moot of the crew's namespace is going, or "" while it is live. Reasons: the
// Moot no longer exists or has a deletion timestamp, its namespace is terminating or gone, or its store
// can never come up (see storeDown). Its store goes with a going Moot, so a crew that retires then has
// nowhere to promote its facts, and waiting on the store would hold the crew, and so the Moot's
// deletion, forever.
func (r *CrewReconciler) mootEnding(ctx context.Context, namespace string) (string, error) {
	moot, err := mootOf(ctx, r.Client, namespace)
	if err != nil {
		return "", err
	}
	if moot == nil {
		return "the Moot no longer exists", nil
	}
	if !moot.DeletionTimestamp.IsZero() {
		return "the Moot is being deleted", nil
	}
	ns := &corev1.Namespace{}
	switch err = r.Get(ctx, client.ObjectKey{Name: namespace}, ns); {
	case errors.IsNotFound(err):
		return "the namespace is gone", nil
	case err != nil:
		return "", err
	case !ns.DeletionTimestamp.IsZero() || ns.Status.Phase == corev1.NamespaceTerminating:
		return "the namespace is terminating", nil
	}
	return r.storeDown(ctx, namespace)
}

// storeDown says why the Moot's store can never take facts, or "" while it may still come up. Only a
// terminal state counts: its Deployment is missing, or its rollout gave up (Progressing is False with
// reason ProgressDeadlineExceeded, which a pod stuck on an image pull reaches). A store that is merely
// starting or restarting (first rollout, node drain, rolling update) has no available replica for a
// while, and skipping then would lose the crew's facts, so the retirement retries until it is
// available. The decision reads the Deployment's state, never elapsed time.
func (r *CrewReconciler) storeDown(ctx context.Context, namespace string) (string, error) {
	dep := &appsv1.Deployment{}
	switch err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: MootStoreName}, dep); {
	case errors.IsNotFound(err):
		return "the Moot's store does not exist", nil
	case err != nil:
		return "", err
	case rolloutGaveUp(dep):
		return "the Moot's store did not come up (its rollout exceeded its progress deadline)", nil
	}
	return "", nil
}

// rolloutGaveUp reports whether the Deployment's rollout has failed for good: Progressing is False with
// reason ProgressDeadlineExceeded.
func rolloutGaveUp(dep *appsv1.Deployment) bool {
	for _, c := range dep.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing {
			return c.Status == corev1.ConditionFalse && c.Reason == "ProgressDeadlineExceeded"
		}
	}
	return false
}

// retireCrewMemory writes up a retiring crew: its facts move to the Moot's memory, where every crew
// of the Moot reads them, and the rest of its scope is forgotten. Nothing about a person moves,
// because only the crew's scope is read. It runs only for a crew of the namespace whose Moot the
// store serves, and a failure is returned so the finalizer keeps the crew and the retirement is
// tried again: a crew that retires must not leave behind what only it knew.
func (r *CrewReconciler) retireCrewMemory(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	store := r.MemoryStore.of(crew.Namespace)
	if store == nil {
		return nil
	}
	n, err := store.Promote(ctx, crew.Name)
	if err != nil {
		return fmt.Errorf("promote the crew's facts: %w", err)
	}
	if err := store.EraseCrew(ctx, crew.Name); err != nil {
		return fmt.Errorf("forget the crew's scope: %w", err)
	}
	logf.FromContext(ctx).Info("Moved the crew's facts to the Moot's memory on retirement", "crew", crew.Name, "facts", n)
	return nil
}
