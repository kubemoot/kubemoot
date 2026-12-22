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
	"os"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/source"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	crewFinalizer   = "kubemoot.ai/crew-finalizer"
	crewGatewayPort = int32(8080)
)

// CrewReconciler reconciles a Crew object
type CrewReconciler struct {
	client.Client
	Scheme      *runtime.Scheme
	ConfigCache *ConfigCache
	NATS        *kubemootnats.Pool
	// Accounts tells a crew whose account never had storage from one whose server is down. Nil waits for the server.
	Accounts AccountStorage
	// Recorder emits events on a Crew whose deletion cleanup fails. Nil emits none.
	Recorder events.EventRecorder
	// NetPol applies the network policy of the crew's discussion gateway. Nil generates none.
	NetPol *NetPolicySync
	// MemoryStore keeps the memory of the Moot whose namespace it serves. A crew of that
	// namespace that retires has its facts promoted to the Moot, and what is left of its scope
	// forgotten, before its assets go. Nil keeps no memory in a store and promotes nothing.
	MemoryStore StoreOf[CrewRetirement]
	// Lifecycle holds the defaults of ephemeral crews: the idle window and the write-up safety window.
	// The zero value takes the defaults.
	Lifecycle LifecycleSettings
	// Ledger keeps the entry of each retired crew in the Moot store's audit trail. Nil keeps the
	// retirement's Event alone.
	Ledger StoreOf[CrewLedger]
	// Activity says when the operator has read the backlog of an ephemeral crew's discussion stream. An
	// ephemeral crew is never retired before. Nil waits for nothing.
	Activity ActivityState
	// retire replaces the bus for asking a retiring crew for its write-up in tests.
	retire retireRequester
	// now replaces the clock in tests.
	now func() time.Time
	// assets replaces NATS for the removal of a deleted crew's streams and buckets in tests.
	assets crewAssetRemover
	// heartbeats replaces the crew's agent state bucket for reading the agents' heartbeats in tests.
	heartbeats heartbeatReader
}

// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=agents,verbs=get;list;watch;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=serviceaccounts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=namespaces,verbs=get;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;create;update
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterrolebindings,verbs=get;list;watch;create;update;patch;delete

// Reconcile handles Crew reconciliation
func (r *CrewReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	crew := &kubemootv1alpha1.Crew{}
	if err := r.Get(ctx, req.NamespacedName, crew); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !crew.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, crew)
	}

	if result, err, handled := r.ensureFinalizer(ctx, crew); handled {
		return result, err
	}

	log.Info("Reconciling Crew", "name", crew.Name)

	if _, err := crewscope.New(crew.Namespace, crew.Name); err != nil {
		return r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Crew name cannot scope NATS subjects: %v", err))
	}

	moot, err := r.labelNamespaceAndFindMoot(ctx, crew)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.ensureAgentServiceAccount(ctx, crew); err != nil {
		return r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Failed to reconcile the agents' ServiceAccount: %v", err))
	}
	provenance := crewProvenance(crew)
	r.reconcileNamespaceCrews(ctx, crew, provenance)
	recordCrewRevision(crew, provenance, metav1.Now())
	r.replicateImagePullSecrets(ctx, crew)

	agents, coordinatorName, err := r.discoverAgents(ctx, crew)
	if err != nil {
		return r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Failed to list agents: %v", err))
	}

	r.adoptCrewAgents(ctx, crew, agents.Items)
	crew.Status.AgentCount = int32(len(agents.Items))
	crew.Status.CoordinatorRef = coordinatorName

	r.setDiscussionEndpoint(crew, moot)

	if err := r.reconcileSettingsAndArchetype(ctx, crew, moot); err != nil {
		return ctrl.Result{}, err
	}
	r.reconcileContext(crew, agents.Items)
	result, err := r.withContextRefresh(crew, func() (ctrl.Result, error) {
		return r.updateAssessedStatus(ctx, crew, assessCrew(agents.Items, coordinatorName))
	})
	if err != nil {
		return result, err
	}
	return r.withLifecycle(ctx, crew, result)
}

// labelNamespaceAndFindMoot records the Crew on its namespace and returns the Moot that owns it: every crew has one.
func (r *CrewReconciler) labelNamespaceAndFindMoot(ctx context.Context, crew *kubemootv1alpha1.Crew) (*kubemootv1alpha1.Moot, error) {
	if err := r.reconcileNamespaceLabel(ctx, crew); err != nil {
		return nil, err
	}
	return r.ensureOwningMoot(ctx, crew)
}

// withLifecycle takes an ephemeral crew a step toward retirement after its status is written, and
// combines the requeue with the status step's: the sooner one wins.
func (r *CrewReconciler) withLifecycle(ctx context.Context, crew *kubemootv1alpha1.Crew, result ctrl.Result) (ctrl.Result, error) {
	next, err := r.reconcileLifecycle(ctx, crew)
	if err != nil {
		return next, err
	}
	if next.RequeueAfter > 0 && (result.RequeueAfter == 0 || next.RequeueAfter < result.RequeueAfter) {
		result.RequeueAfter = next.RequeueAfter
	}
	return result, nil
}

// ensureOwningMoot returns the namespace's Moot, made with secure defaults when it has none, and makes
// it, and the parent crew of a sub-crew, the owners of the crew.
func (r *CrewReconciler) ensureOwningMoot(ctx context.Context, crew *kubemootv1alpha1.Crew) (*kubemootv1alpha1.Moot, error) {
	moot, err := ensureMoot(ctx, r.Client, crew.Namespace)
	if err != nil {
		return nil, err
	}
	return moot, r.reconcileOwners(ctx, crew, moot)
}

// ensureFinalizer adds the crew's finalizer when it is missing. It reports handled when it did or
// failed to, and the reconcile then returns the result and error: it starts again with the
// finalizer in place.
func (r *CrewReconciler) ensureFinalizer(ctx context.Context, crew *kubemootv1alpha1.Crew) (ctrl.Result, error, bool) {
	if controllerutil.ContainsFinalizer(crew, crewFinalizer) {
		return ctrl.Result{}, nil, false
	}
	if err := addFinalizer(ctx, r.Client, crew, crewFinalizer); err != nil {
		return ctrl.Result{}, err, true
	}
	return requeueNow(), nil, true
}

// reconcileCrewSettings records what the crew's own settings and its Moot say.
func (r *CrewReconciler) reconcileCrewSettings(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) {
	r.reconcileRetention(crew)
	r.reconcilePersonMemory(crew)
	reconcileMootCondition(crew, moot)
	reconcileRestriction(crew, moot)
}

// reconcileSettingsAndArchetype records what the crew's settings and its Moot say, then the archetype it runs on.
func (r *CrewReconciler) reconcileSettingsAndArchetype(ctx context.Context, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) error {
	r.reconcileCrewSettings(crew, moot)
	if err := r.reconcileArchetype(ctx, crew, moot); err != nil {
		return err
	}
	return r.reconcileSchedulingPolicy(ctx, crew)
}

// reconcileArchetype records the ArchetypeResolved condition: which CrewArchetype the crew runs on, and,
// when it names none, a recommendation to name one.
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewarchetypes,verbs=get;list;watch
func (r *CrewReconciler) reconcileArchetype(ctx context.Context, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) error {
	arch, choice, err := crewArchetypeWith(ctx, r.Client, crew, moot)
	if err != nil {
		return fmt.Errorf("reading CrewArchetype %s: %w", choice.Name, err)
	}
	setArchetypeCondition(&crew.Status.Conditions, crew.Generation, archetypeCondition(choice, arch != nil, "CrewArchetype"))
	crew.Status.Archetype = resolvedArchetypeName(choice, arch != nil)
	return nil
}

// reconcileSchedulingPolicy records the SchedulingPolicyResolved condition: which scheduling
// policy applies to the crew (the one it names, its archetype's default or the install default).
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewschedulingpolicies,verbs=get;list;watch
func (r *CrewReconciler) reconcileSchedulingPolicy(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	res, err := resolveSchedulingPolicy(ctx, r.Client, crew.Namespace, crew)
	if err != nil {
		return err
	}
	c := res.Condition()
	c.ObservedGeneration = crew.Generation
	meta.SetStatusCondition(&crew.Status.Conditions, c)
	return nil
}

// reconcileNamespaceLabel records the Crew on its namespace, for the network policy baseline and
// the cross-namespace allows, while generated network policies are on. It never overwrites a label
// that is there (the same rule the namespace reconciler follows), so Crews from several sources do not
// rewrite each other's value. Protected namespaces are never labeled. A namespace's lifecycle belongs
// to its Moot alone: no Crew deletes or asks to delete a namespace.
func (r *CrewReconciler) reconcileNamespaceLabel(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	if isProtectedNamespace(crew.Namespace) || !r.NetPol.GeneratesPolicies() {
		return nil
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: crew.Namespace}, ns); err != nil {
		return client.IgnoreNotFound(err)
	}
	crewName, err := firstCrewIn(ctx, r, crew.Namespace)
	if err != nil {
		return err
	}
	return ensureCrewLabel(ctx, r.Client, ns, crewName)
}

// replicateImagePullSecrets ensures image pull secrets exist in the crew namespace.
// The operator references these on pods, but the secrets must exist in each namespace.
func (r *CrewReconciler) replicateImagePullSecrets(ctx context.Context, crew *kubemootv1alpha1.Crew) {
	replicateImagePullSecrets(ctx, r.Client, r.ConfigCache, crew.Namespace)
	replicateNATSSecrets(ctx, r.Client, crew.Namespace)
}

// discoverAgents lists agents belonging to this crew and identifies the coordinator.
func (r *CrewReconciler) discoverAgents(ctx context.Context, crew *kubemootv1alpha1.Crew) (kubemootv1alpha1.AgentList, string, error) {
	agents, err := r.listCrewAgents(ctx, crew)
	if err != nil {
		return agents, "", err
	}
	// a template is dormant: it is neither a member of the roster nor the coordinator
	agents.Items = kubemootv1alpha1.LiveAgents(agents.Items)

	var coordinatorName string
	for i := range agents.Items {
		if isCoordinator(&agents.Items[i]) {
			coordinatorName = agents.Items[i].Name
			break
		}
	}
	return agents, coordinatorName, nil
}

// setDiscussionEndpoint records where the crew is asked: the Moot's door, at the crew's path on the
// shared Gateway when the install has one, else the door's Service. A crew with discussion disabled
// has none.
func (r *CrewReconciler) setDiscussionEndpoint(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) {
	crew.Status.DiscussionEndpoint = ""
	if crew.Spec.Discussion == nil || crew.Spec.Discussion.IsEnabled() {
		crew.Status.DiscussionEndpoint = mootDoor(moot).endpoint(os.Getenv("GATEWAY_HOSTNAME"), crew)
	}
}

func (r *CrewReconciler) handleDeletion(ctx context.Context, crew *kubemootv1alpha1.Crew) (ctrl.Result, error) {
	if err := r.deleteCrewAgents(ctx, crew); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to delete Crew agents; keeping finalizer", "crew", crew.Name)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	if err := r.retireMemoryUnlessMootEnds(ctx, crew); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to promote the Crew's facts to the Moot; keeping finalizer", "crew", crew.Name)
		r.warn(crew, "MemoryPromotionFailed", "Moving the crew's facts to the Moot failed and is retried.")
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	if err := r.removeCrewAssets(ctx, crew); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to remove the Crew's streams and buckets; keeping finalizer",
			"crew", crew.Name)
		r.recordDeletionFailure(crew, err)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	r.removeNamespaceCrew(ctx, crew)
	// Last: a memory write that passed its Crew check before the deletion began may have landed after the
	// retirement above. Nothing of the crew runs now, so what is left in its scope is erased for good.
	if err := r.eraseCrewScopeLast(ctx, crew); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to forget the Crew's scope; keeping finalizer", "crew", crew.Name)
		r.warn(crew, "MemoryErasureFailed", "Forgetting the crew's memory scope failed and is retried.")
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	return ctrl.Result{}, removeFinalizer(ctx, r.Client, crew, crewFinalizer)
}

// eraseCrewScopeLast erases the crew's scope once more, as the finalizer's last step. The scope is empty after
// the retirement unless a write raced it (the write's Crew check is not atomic with the write); this removes
// what such a write left. Skipped like the retirement when the Moot is going or there is no store.
func (r *CrewReconciler) eraseCrewScopeLast(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	store := r.MemoryStore.of(crew.Namespace)
	if store == nil {
		return nil
	}
	if why, err := r.mootEnding(ctx, crew.Namespace); err != nil || why != "" {
		return err
	}
	return store.EraseCrew(ctx, crew.Name)
}

// retireMemoryUnlessMootEnds promotes the crew's facts, except when its Moot is going: the store is
// going with it and the facts have nowhere to live, so promotion is skipped, and an event says so. The
// promotion is retried only while the Moot is live and its store is temporarily unavailable.
func (r *CrewReconciler) retireMemoryUnlessMootEnds(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	why, err := r.mootEnding(ctx, crew.Namespace)
	if err != nil {
		return err
	}
	if why != "" {
		logf.FromContext(ctx).Info("Skipping the promotion of the Crew's facts", "crew", crew.Name, "reason", why)
		msg := "The crew's facts were not moved to the Moot's memory: " + why + "."
		r.note(crew, "MemoryPromotionSkipped", msg)
		r.recordSkippedPromotion(ctx, crew, msg)
		return nil
	}
	return r.retireCrewMemory(ctx, crew)
}

// recordSkippedPromotion puts the skipped promotion on the Crew's status message. The crew is going, so a
// failed write is only logged.
func (r *CrewReconciler) recordSkippedPromotion(ctx context.Context, crew *kubemootv1alpha1.Crew, msg string) {
	crew.Status.Message = msg
	if err := r.Status().Update(ctx, crew); err != nil {
		logf.FromContext(ctx).Info("Could not record the skipped promotion on the Crew status", "crew", crew.Name, "error", err.Error())
	}
}

// bindsServiceAccount reports whether the binding names the service account.
func bindsServiceAccount(crb *rbacv1.ClusterRoleBinding, name, namespace string) bool {
	for _, s := range crb.Subjects {
		if s.Kind == rbacv1.ServiceAccountKind && s.Name == name && s.Namespace == namespace {
			return true
		}
	}
	return false
}

// scopeOf returns the crew's namespace and name as a crewscope.Scope. Reconcile
// rejects a crew whose name is not a single NATS token before any name is built.
func scopeOf(crew *kubemootv1alpha1.Crew) crewscope.Scope {
	return crewscope.Scope{Namespace: crew.Namespace, Crew: crew.Name}
}

func (r *CrewReconciler) updateStatus(ctx context.Context, crew *kubemootv1alpha1.Crew, phase string, ready bool, message string) (ctrl.Result, error) {
	crew.Status.Phase = phase
	crew.Status.Ready = ready
	crew.Status.Message = message
	crew.Status.ObservedGeneration = crew.Generation

	// Ready says the crew is reconciled as declared. A crew that waits for capacity is
	// reconciled, so its reason is Reconciled, not its phase.
	reason := phase
	if ready {
		reason = reasonCrewReconciled
	}
	readyStatus := metav1.ConditionFalse
	if ready {
		readyStatus = metav1.ConditionTrue
	}
	setCrewCondition(crew, conditionTypeReady, readyStatus, reason, message)

	if err := r.Status().Update(ctx, crew); err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: 10_000_000_000}, nil // 10s
	}
	return ctrl.Result{}, nil
}

// updateAssessedStatus writes the status the agents' assessment calls for: the Ready
// condition and, once the agents are assessed, the CapacityAvailable condition.
func (r *CrewReconciler) updateAssessedStatus(ctx context.Context, crew *kubemootv1alpha1.Crew, a crewAssessment) (ctrl.Result, error) {
	if capacity := r.withScheduler(a.capacity); capacity != nil {
		setCrewCapacity(crew, *capacity)
	}
	return r.updateStatus(ctx, crew, a.phase, a.ready, a.message)
}

// withScheduler lets a missing scheduler override the capacity the agents' phases say: with no
// placement service no model call is placed, whatever the agents' phases are. The crew stays
// Ready, because the component that observes the fault reports it once, on the KubemootConfig.
// The override also applies when the agents have said nothing about capacity: the scheduler's
// absence is a fact about the install, not about the agents.
func (r *CrewReconciler) withScheduler(capacity *crewCapacity) *crewCapacity {
	message, down := r.ConfigCache.schedulerUnavailableMessage()
	if !down {
		return capacity
	}
	return &crewCapacity{metav1.ConditionFalse, reasonSchedulerUnavailable,
		"Kubemoot's scheduler is not available: " + message}
}

// setCrewCapacity records the CapacityAvailable condition, which reports whether a model in
// the cluster catalog can run the crew's agents now, apart from the Ready condition.
func setCrewCapacity(crew *kubemootv1alpha1.Crew, c crewCapacity) {
	setCrewCondition(crew, conditionTypeCapacityAvailable, c.status, c.reason, c.message)
}

// setCrewCondition records one status condition at the Crew's current generation.
func setCrewCondition(crew *kubemootv1alpha1.Crew, conditionType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&crew.Status.Conditions, metav1.Condition{
		Type:               conditionType,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: crew.Generation,
		LastTransitionTime: metav1.Now(),
	})
}

// SetupWithManager sets up the controller with the Manager
func (r *CrewReconciler) SetupWithManager(mgr ctrl.Manager) error {
	b := ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Crew{}).
		// The ServiceAccount the crew's agents run as is made again when it is deleted.
		Owns(&corev1.ServiceAccount{}).
		// A crew's readiness is derived from its agents' phases.
		Watches(&kubemootv1alpha1.Agent{}, enqueueCrewForAgent()).
		// A tool server that takes the asking person's token, and the tool gateway that
		// leases it, change what a crew's gateway is told and what its condition says.
		Watches(&kubemootv1alpha1.MCPServer{}, enqueueCrewsInNamespace(mgr.GetClient())).
		Watches(&kubemootv1alpha1.MCPGateway{}, enqueueCrewsInNamespace(mgr.GetClient())).
		// The namespace's Moot decides what a crew's status says of its door and rules.
		Watches(&kubemootv1alpha1.Moot{}, enqueueCrewsOfMoot(mgr.GetClient()),
			builder.WithPredicates(mootRulesOrNamespaceChanged)).
		// The CrewArchetype a crew runs on being installed or removed changes its ArchetypeResolved condition.
		Watches(&kubemootv1alpha1.CrewArchetype{}, enqueueCrewsOnCrewArchetypeChange(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// A CrewSchedulingPolicy appearing, changing or going changes the SchedulingPolicyResolved
		// condition of the crews that name it (the field index on spec.schedulingPolicyRef).
		Watches(&kubemootv1alpha1.CrewSchedulingPolicy{}, enqueueCrewsOnCSPChange(mgr.GetClient()),
			builder.WithPredicates(policySpecChanged)).
		// Re-reconcile every Crew when KubemootConfig changes, so a rotated image pull secret
		// list reaches each crew namespace.
		Watches(
			&kubemootv1alpha1.KubemootConfig{},
			enqueueAllOnKubemootConfigChange(mgr.GetClient(), r.ConfigCache,
				func() client.ObjectList { return &kubemootv1alpha1.CrewList{} },
				"crew"),
		).
		// A rotated image pull secret reaches the crew namespace copies at once.
		Watches(&corev1.Secret{}, enqueueCrewsForSecret(mgr.GetClient(), r.ConfigCache),
			builder.WithPredicates(sourceSecretPredicate()))
	if r.Activity != nil {
		// A crew whose status has caught up with its stream is looked at again.
		b = b.WatchesRawSource(source.Channel(r.Activity.Events(), &handler.EnqueueRequestForObject{}))
	}
	return b.Complete(r)
}
