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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// crewMemoryBucket is the NATS KV bucket holding crew working memory; keys are
// <ns>.<crew>.<topic>.<key>. Must match the agent-runtime CrewMemoryClient and the
// operator nats-streams-job. Purged per-crew on Crew deletion.
const crewMemoryBucket = crewmemory.Bucket

// requeueIf asks for a retry in personMemoryRetry when retry is set and the result asks for no
// sooner one.
func requeueIf(result ctrl.Result, retry bool) ctrl.Result {
	if retry && result.RequeueAfter == 0 {
		result.RequeueAfter = personMemoryRetry
	}
	return result
}

// personMemoryRetry is how soon a failed removal of person memory is tried again.
const personMemoryRetry = 30 * time.Second

const (
	crewFinalizer       = "kubemoot.ai/crew-finalizer"
	crewGatewayPort     = int32(8080)
	manageNamespaceAnno = "kubemoot.ai/manage-namespace"
)

// CrewReconciler reconciles a Crew object
type CrewReconciler struct {
	client.Client
	Scheme        *runtime.Scheme
	ConfigCache   *ConfigCache
	NATSPublisher *kubemootnats.Publisher
	// Recorder emits events on a Crew whose deletion cleanup fails. Nil emits none.
	Recorder events.EventRecorder
	// NetPol applies the network policy of the crew's discussion gateway. Nil generates none.
	NetPol *NetPolicySync
	// RegisteredAccounts are the connected-account names this install has registered a client
	// for; a crew declaring any other name reports UnregisteredAccount. Nil registers none.
	RegisteredAccounts RegisteredAccounts
	// GatewayTLS issues the gateways' serving certificates. Nil serves the gateways plain.
	GatewayTLS *GatewayTLS
	// AskerPolicyHosts are the policy decision point hosts this install trusts for a crew's
	// external askers rule. A rule naming any other host is refused and reported on the Crew.
	AskerPolicyHosts identity.PolicyHosts
	// AccountBrokerURL is the liaison's account broker, given to the gateway of a crew whose askers
	// rule is connectedAccount. Empty gives none.
	AccountBrokerURL string
	// bus replaces NATSPublisher for discussion-state cleanup in tests.
	bus crewDiscussionBus
	// personStore replaces NATSPublisher for the removal of person memory in tests.
	personStore personMemoryStore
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

	if err := r.reconcileNamespaceLabel(ctx, crew); err != nil {
		return ctrl.Result{}, err
	}
	moot, err := mootOf(ctx, r.Client, crew.Namespace)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileNetworkPolicies(ctx, crew, moot); err != nil {
		return r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Failed to reconcile network policies: %v", err))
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

	if result, err, handled := r.reconcileDiscussion(ctx, crew, moot); handled {
		return result, err
	}

	retryPersonMemory := r.reconcileCrewSettings(crew, moot)
	result, err := r.updateAssessedStatus(ctx, crew, assessCrew(agents.Items, coordinatorName))
	return r.withCertCheck(requeueIf(result, retryPersonMemory), crew, moot), err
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

// runsOwnDoor reports whether the crew runs a discussion gateway of its own: it is enabled and its
// namespace has no Moot. With a Moot the namespace's one door serves the crew, and with
// discussion disabled nothing does.
func runsOwnDoor(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) bool {
	return moot == nil && crew.Spec.Discussion != nil && crew.Spec.Discussion.IsEnabled()
}

// reconcileCrewSettings records what the crew's own settings and its Moot say, and reports whether
// removing the facts kept about people failed and is to be tried again.
func (r *CrewReconciler) reconcileCrewSettings(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) (retryPersonMemory bool) {
	r.reconcileRetention(crew)
	retryPersonMemory = r.reconcilePersonMemory(crew)
	reconcileMootCondition(crew, moot)
	reconcileRestriction(crew, moot)
	return retryPersonMemory
}

// reconcileNetworkPolicies applies the policy that admits callers from outside the namespace to
// the crew's own discussion gateway, or removes it when the crew runs none (the namespace's
// Moot has the door's policies).
func (r *CrewReconciler) reconcileNetworkPolicies(ctx context.Context, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) error {
	if r.NetPol == nil {
		return nil
	}
	if !runsOwnDoor(crew, moot) {
		return r.NetPol.Apply(ctx, crew, crew.Namespace, nil)
	}
	return r.doors().reconcileNetworkPolicies(ctx, crewDoor(crew))
}

// reconcileNamespaceLabel puts the crew label on the namespace of a Crew, so the
// namespace is selected by the network policy baseline and by the cross-namespace
// allows. While generated network policies are on it runs for every Crew, however it was
// created, and never overwrites a label that is there (the same rule the namespace
// reconciler follows), so Crews from several sources do not rewrite each other's value.
// With them off it runs only for a Crew that asks for namespace management (the
// kubemoot.ai/manage-namespace annotation) and records that Crew on the namespace. The
// label is bookkeeping: deletion also requires the namespace to carry
// kubemoot.ai/managed-namespace=true, which only a Namespace-level author can set.
// Protected namespaces are never labeled.
func (r *CrewReconciler) reconcileNamespaceLabel(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	if isProtectedNamespace(crew.Namespace) {
		return nil
	}
	generated := r.NetPol.GeneratesPolicies()
	if !generated && !crewRequestsNamespaceManagement(crew) {
		return nil
	}

	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: crew.Namespace}, ns); err != nil {
		return client.IgnoreNotFound(err)
	}
	if generated {
		crewName, err := firstCrewIn(ctx, r, crew.Namespace)
		if err != nil {
			return err
		}
		return ensureCrewLabel(ctx, r.Client, ns, crewName)
	}
	return r.recordManagedCrew(ctx, ns, crew)
}

// recordManagedCrew sets the crew label on a namespace to the Crew that asked for its
// management, replacing another value.
func (r *CrewReconciler) recordManagedCrew(ctx context.Context, ns *corev1.Namespace, crew *kubemootv1alpha1.Crew) error {
	if ns.Labels[labelCrew] == crew.Name {
		return nil
	}
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	ns.Labels[labelCrew] = crew.Name
	ns.Labels[labelManagedBy] = managedByValue
	// A failed write (a conflict with the namespace reconciler, for one) requeues the Crew.
	return r.Update(ctx, ns)
}

// replicateImagePullSecrets ensures image pull secrets exist in the crew namespace.
// The operator references these on pods, but the secrets must exist in each namespace.
func (r *CrewReconciler) replicateImagePullSecrets(ctx context.Context, crew *kubemootv1alpha1.Crew) {
	for _, ref := range r.ConfigCache.GetImagePullSecrets() {
		replicateSecret(ctx, r.Client, ref.Name, crew.Namespace)
	}
	replicateNATSSecrets(ctx, r.Client, crew.Namespace)
}

// discoverAgents lists agents belonging to this crew and identifies the coordinator.
func (r *CrewReconciler) discoverAgents(ctx context.Context, crew *kubemootv1alpha1.Crew) (kubemootv1alpha1.AgentList, string, error) {
	agents, err := r.listCrewAgents(ctx, crew)
	if err != nil {
		return agents, "", err
	}

	var coordinatorName string
	for i := range agents.Items {
		if isCoordinator(&agents.Items[i]) {
			coordinatorName = agents.Items[i].Name
			break
		}
	}
	return agents, coordinatorName, nil
}

// reconcileDiscussion deploys the crew's own discussion gateway when the namespace has no Moot,
// and returns whether the caller should return early. With a Moot the crew has no gateway of its
// own: any it ran before is removed, and its endpoint is the Moot's door. When handled is true,
// the caller must return the provided result and error.
func (r *CrewReconciler) reconcileDiscussion(ctx context.Context, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) (ctrl.Result, error, bool) {
	doors := r.doors()
	if moot != nil {
		if err := doors.retire(ctx, crew); err != nil {
			res, err := r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Failed to remove the crew's own gateway: %v", err))
			return res, err, true
		}
		crew.Status.DiscussionEndpoint = ""
		if crew.Spec.Discussion == nil || crew.Spec.Discussion.IsEnabled() {
			crew.Status.DiscussionEndpoint = mootDoor(moot).endpoint(os.Getenv("GATEWAY_HOSTNAME"), crew)
		}
		return ctrl.Result{}, nil, false
	}
	if !runsOwnDoor(crew, moot) {
		if err := doors.retire(ctx, crew); err != nil {
			res, err := r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Failed to remove the crew's own gateway: %v", err))
			return res, err, true
		}
		crew.Status.DiscussionEndpoint = ""
		return ctrl.Result{}, nil, false
	}
	d := crewDoor(crew)
	ready, err := doors.reconcile(ctx, d)
	if err != nil {
		res, err := r.updateStatus(ctx, crew, "Error", false, fmt.Sprintf("Failed to reconcile the discussion gateway: %v", err))
		return res, err, true
	}
	r.setDiscussionEndpoint(crew)
	if !ready {
		res, err := r.updateStatus(ctx, crew, phaseDeploying, false, "Discussion gateway starting")
		return res, err, true
	}
	return ctrl.Result{}, nil, false
}

// setDiscussionEndpoint sets the external endpoint (the crew's namespaced path on
// the shared Gateway) or falls back to the in-cluster service address.
func (r *CrewReconciler) setDiscussionEndpoint(crew *kubemootv1alpha1.Crew) {
	crew.Status.DiscussionEndpoint = crewDoor(crew).endpoint(os.Getenv("GATEWAY_HOSTNAME"), crew)
}

func (r *CrewReconciler) handleDeletion(ctx context.Context, crew *kubemootv1alpha1.Crew) (ctrl.Result, error) {
	agentNames := r.crewAgentNames(ctx, crew)
	if err := r.deleteCrewAgents(ctx, crew); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to delete Crew agents; keeping finalizer", "crew", crew.Name)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	if err := r.purgeCrewDiscussions(ctx, crew, agentNames); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to purge Crew discussion state; keeping finalizer", "crew", crew.Name)
		r.recordDeletionFailure(crew, err)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	r.doors().deleteClusterRBAC(ctx, crewDoor(crew))
	r.removeNamespaceCrew(ctx, crew)
	r.deleteManagedNamespace(ctx, crew)
	r.purgeCrewMemory(ctx, crew)

	return ctrl.Result{}, removeFinalizer(ctx, r.Client, crew, crewFinalizer)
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

// deleteManagedNamespace deletes the Crew's namespace only when the Crew asked
// for it (kubemoot.ai/manage-namespace annotation) and the namespace itself opted
// in (kubemoot.ai/managed-namespace=true). Protected and shared namespaces are
// never deleted.
func (r *CrewReconciler) deleteManagedNamespace(ctx context.Context, crew *kubemootv1alpha1.Crew) {
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: crew.Namespace}, ns); err != nil {
		return
	}
	if !r.isManagedNamespace(ns, crew) {
		return
	}
	log := logf.FromContext(ctx)
	log.Info("Deleting crew namespace", "namespace", crew.Namespace)
	if err := r.Delete(ctx, ns); err != nil && !errors.IsNotFound(err) {
		log.Error(err, "Failed to delete namespace", "namespace", crew.Namespace)
	}
}

// isManagedNamespace reports whether the operator may delete the namespace on
// behalf of the crew: the Crew requested it by annotation and the namespace
// consents through its own label (see namespaceDeletableForCrew).
func (r *CrewReconciler) isManagedNamespace(ns *corev1.Namespace, crew *kubemootv1alpha1.Crew) bool {
	return crewRequestsNamespaceManagement(crew) && namespaceDeletableForCrew(ns, crew.Name)
}

// purgeCrewMemory removes this crew's working memory — facts are crew-scoped
// (<ns>.<crew>.*) in a shared bucket, so they would otherwise orphan when the crew is
// deleted. Crew UPDATE keeps memory; only DELETE purges. See [[Crew Working Memory]].
func (r *CrewReconciler) purgeCrewMemory(ctx context.Context, crew *kubemootv1alpha1.Crew) {
	if r.NATSPublisher == nil {
		return
	}
	log := logf.FromContext(ctx)
	if n, err := r.NATSPublisher.PurgeKVPrefix(crewMemoryBucket, scopeOf(crew).MemoryPrefix()); err != nil {
		log.Error(err, "Failed to purge crew working memory", "crew", crew.Name)
	} else if n > 0 {
		log.Info("Purged crew working memory on deletion", "crew", crew.Name, "facts", n)
	}
}

// crewGatewayName is the name of a crew's own discussion gateway resources (a crew in a
// namespace with no Moot), which is also the host of the Service the tool gateway leases from.
func crewGatewayName(crew *kubemootv1alpha1.Crew) string {
	return crew.Name + "-discussion"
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
	if a.capacity != nil {
		setCrewCapacity(crew, *a.capacity)
	}
	return r.updateStatus(ctx, crew, a.phase, a.ready, a.message)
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
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Crew{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ServiceAccount{}).
		// A gateway's serving certificate is made again when it is deleted or edited.
		Owns(&corev1.Secret{}, builder.WithPredicates(labelledInstallCALeaf())).
		Owns(&networkingv1.NetworkPolicy{}).
		// A crew's readiness is derived from its agents' phases.
		Watches(&kubemootv1alpha1.Agent{}, enqueueCrewForAgent()).
		// A tool server that takes the asking person's token, and the tool gateway that
		// leases it, change what a crew's gateway is told and what its condition says.
		Watches(&kubemootv1alpha1.MCPServer{}, enqueueCrewsInNamespace(mgr.GetClient())).
		Watches(&kubemootv1alpha1.MCPGateway{}, enqueueCrewsInNamespace(mgr.GetClient())).
		// The namespace's Moot decides which door serves a crew and what it says of it: a crew
		// takes its own gateway back when the Moot is deleted, and gives it up when one appears.
		Watches(&kubemootv1alpha1.Moot{}, enqueueCrewsInNamespace(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// Re-reconcile every Crew when KubemootConfig changes so a
		// discussionGateway image bump propagates to the Deployment
		// spec without per-CR annotation. See kubemootconfig_propagation.go.
		Watches(
			&kubemootv1alpha1.KubemootConfig{},
			enqueueAllOnKubemootConfigChange(mgr.GetClient(), r.ConfigCache,
				func() client.ObjectList { return &kubemootv1alpha1.CrewList{} },
				"crew"),
		).
		// A rotated image pull secret reaches the crew namespace copies at once.
		Watches(&corev1.Secret{}, enqueueCrewsForSecret(mgr.GetClient(), r.ConfigCache),
			builder.WithPredicates(sourceSecretPredicate())).
		// A new gateway CA means every crew's certificate is made again.
		Watches(&corev1.Secret{}, enqueueCrewsOnCA(mgr.GetClient()), builder.WithPredicates(caSecretPredicate(r.installCA()))).
		Complete(r)
}
