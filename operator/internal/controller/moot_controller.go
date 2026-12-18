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
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// reasonDeletingCrews is the Ready reason of a Moot being deleted while its Crews retire.
const reasonDeletingCrews = "DeletingCrews"

const mootFinalizer = "kubemoot.ai/moot-finalizer"

// mootNotYetWiredMessage is what a condition says while nothing acts on its section.
const mootNotYetWiredMessage = "nothing acts on this section of the Moot yet"

// mootConditionTypes are the conditions a Moot reports, in the order they are listed.
var mootConditionTypes = []string{
	kubemootv1alpha1.MootConditionReady,
	kubemootv1alpha1.MootConditionAuthentication,
	kubemootv1alpha1.MootConditionStore,
	kubemootv1alpha1.MootConditionBus,
}

// MootReconciler runs the Moot's door, the one discussion gateway that serves every Crew of the
// namespace, and the Moot's store, and reports the Moot's status: the Crews, a condition for each
// section of the Moot and the door's address. A Moot is cluster scoped and owns one namespace, which
// it creates (or adopts when asked) and deletes with itself. Every namespace with a Crew has a Moot
// (the Crew reconciler makes the default one), so no Crew runs a gateway of its own.
type MootReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// The settings the Moot's door is built from: the same ones a crew's own door gets.
	ConfigCache *ConfigCache
	NetPol      *NetPolicySync
	// GatewayTLS issues the door's serving certificate. Nil serves it plain.
	GatewayTLS *GatewayTLS
	Recorder   events.EventRecorder
	// AskerPolicyHosts are the policy decision point hosts this install trusts for an external
	// askers rule.
	AskerPolicyHosts identity.PolicyHosts
	// AccountBrokerURL is the liaison's account broker. Empty gives the door none.
	AccountBrokerURL string
	// RegisteredAccounts are the connected-account names this install has registered a client
	// for; a Moot declaring any other name reports UnregisteredAccount. Nil registers none.
	RegisteredAccounts RegisteredAccounts
	// Bus is where the bus reconciler records the state of each namespace's account; the Moot's
	// status.bus and Bus condition follow it. Nil leaves the Bus condition at NotYetWired.
	Bus *BusStates
	// MemoryStore is the Moot store, which the Moot's door is given the address of and a token to
	// call. Nil gives the door none.
	MemoryStore StoreOf[StoreEndpoint]
	// Store is what every Moot's store is built from. Nil runs no store (a status-only test).
	Store *MootStoreConfig
	// Data deletes what the Moot keeps outside its namespace when the Moot is deleted. Nil deletes
	// nothing outside the namespace (a test with no bus).
	Data MootDataRemover
	// Meter is the budget meter's bucket: the operator writes each Moot's limits and reads its use. Nil
	// meters nothing (a status-only test).
	Meter BudgetMeter
	// MeterChanged carries one event per namespace whose use the placement service wrote; the Moot's
	// status.budget follows it. Nil watches nothing.
	MeterChanged <-chan event.GenericEvent
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=core,resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mootarchetypes,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=agents,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=resourcequotas,verbs=get;list;watch

// Reconcile brings a Moot's status up to date.
func (r *MootReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	moot := &kubemootv1alpha1.Moot{}
	if err := r.Get(ctx, req.NamespacedName, moot); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !moot.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.finalize(ctx, moot)
	}

	if !controllerutil.ContainsFinalizer(moot, mootFinalizer) {
		if err := addFinalizer(ctx, r.Client, moot, mootFinalizer); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}

	if owned, err := r.takeNamespace(ctx, moot); err != nil || !owned {
		return ctrl.Result{}, err
	}

	err := r.updateStatus(ctx, moot)
	return r.nextReconcile(moot), err
}

// nextReconcile is when the Moot is looked at again with no change to it. An exhausted budget clears when
// its window ends, a deadline the state names; the door's certificate is checked and renewed in time.
func (r *MootReconciler) nextReconcile(moot *kubemootv1alpha1.Moot) ctrl.Result {
	reset := budgetResetIn(moot, time.Now())
	if !r.runsDoor() || r.GatewayTLS == nil || (reset > 0 && reset < gatewayCertCheckEvery) {
		return ctrl.Result{RequeueAfter: reset}
	}
	return ctrl.Result{RequeueAfter: gatewayCertCheckEvery}
}

// takeNamespace makes the Moot's namespace exist and records it in status before anything is made in it. It
// reports false when the Moot may not have its namespace (the condition says why).
func (r *MootReconciler) takeNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot) (bool, error) {
	base := moot.DeepCopy()
	owned, err := r.reconcileNamespace(ctx, moot)
	if err != nil {
		return false, err
	}
	if owned {
		if err := r.syncNamespaceMetadata(ctx, moot); err != nil {
			return false, err
		}
		// The door and the store pull their images at once: the namespace exists, so the registry
		// pull secret is copied into it, with no Crew needed first.
		if err := r.copyPullSecrets(ctx, moot.Status.Namespace); err != nil {
			return false, err
		}
	}
	moot.Status.ObservedGeneration = moot.Generation
	return owned, r.patchStatus(ctx, moot, base)
}

// copyPullSecrets copies the install's registry pull secrets into the Moot's namespace. A copy that
// failed is an error, so the reconcile is retried with backoff until the state holds: the secret is in the
// namespace. A reconciler with no install settings (a status-only test) copies nothing.
func (r *MootReconciler) copyPullSecrets(ctx context.Context, namespace string) error {
	if !r.runsDoor() {
		return nil
	}
	replicateImagePullSecrets(ctx, r.Client, r.ConfigCache, namespace)
	if missing := uncopiedPullSecrets(ctx, r.Client, r.ConfigCache, namespace); len(missing) > 0 {
		return fmt.Errorf("the pull secret %s could not be copied into namespace %s", strings.Join(missing, ", "), namespace)
	}
	return nil
}

// runsDoor reports whether the reconciler is wired with the install's door settings. Without
// them (a status-only test) it reports the Moot and builds no door.
func (r *MootReconciler) runsDoor() bool { return r.ConfigCache != nil }

// finalize is the cleanup hook of a deleted Moot, and the one place a project is deleted. It runs in
// order, each step waiting on state (the Crew watch wakes it when a Crew goes):
//
//  1. delete the namespace's Crews, and wait until none is left: a retiring Crew promotes its facts
//     through the store, so the door and the store keep serving until the last one has gone;
//  2. take down the door and the store;
//  3. delete the Moot's data outside the namespace: every stream, KV bucket and object store of its
//     NATS account, then the account;
//  4. delete the namespace, only when both ownership labels name this Moot;
//  5. record "Moot <name> deleted" as an Event and a log line, and release the Moot.
//
// A Moot that never got a namespace (it was refused) has nothing to delete.
func (r *MootReconciler) finalize(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	if !controllerutil.ContainsFinalizer(moot, mootFinalizer) {
		return nil
	}
	if ns := moot.Status.Namespace; ns != "" {
		crews, err := r.listAllCrews(ctx, ns)
		if err != nil {
			return err
		}
		if len(crews) > 0 {
			return r.deleteCrews(ctx, moot, crews)
		}
		if err := r.removeOwned(ctx, moot, ns); err != nil {
			return err
		}
	}
	r.recordDeleted(ctx, moot)
	return client.IgnoreNotFound(removeFinalizer(ctx, r.Client, moot, mootFinalizer))
}

// removeOwned takes down what the Moot made and deletes its data and its namespace.
func (r *MootReconciler) removeOwned(ctx context.Context, moot *kubemootv1alpha1.Moot, ns string) error {
	if r.runsStore() {
		if err := r.removeStore(ctx, moot); err != nil {
			return err
		}
	}
	if r.runsDoor() {
		// The door's cluster-scoped RBAC has no owner to collect it. Its namespaced objects go with
		// the Moot or the namespace.
		r.removeDoorRBAC(ctx, moot)
	}
	if r.Data != nil {
		if err := r.Data.RemoveNamespaceData(ctx, ns); err != nil {
			return err
		}
	}
	if err := r.removeBudgetOf(ctx, moot, ns); err != nil {
		return err
	}
	return r.deleteNamespace(ctx, moot)
}

// recordDeleted records, content free, that the Moot was deleted: its name, the user when a client
// said who (the kubemoot.ai/deleted-by annotation; the API server records no requester on the object)
// and the time.
func (r *MootReconciler) recordDeleted(ctx context.Context, moot *kubemootv1alpha1.Moot) {
	by := moot.Annotations[annoDeletedBy]
	if by == "" {
		by = "unknown"
	}
	when := metav1.Now()
	if t := moot.DeletionTimestamp; t != nil {
		when = *t
	}
	logf.FromContext(ctx).Info(fmt.Sprintf("Moot %s deleted", moot.Name), "moot", moot.Name, "namespace", moot.Status.Namespace,
		"by", by, "time", when.UTC().Format(time.RFC3339))
	if r.Recorder != nil {
		r.Recorder.Eventf(moot, nil, corev1.EventTypeNormal, "Deleted", "Delete", "Moot %s deleted by %s at %s",
			moot.Name, by, when.UTC().Format(time.RFC3339))
	}
}

// runsStore reports whether the reconciler is wired with the install's store settings.
func (r *MootReconciler) runsStore() bool { return r.Store != nil && r.ConfigCache != nil }

// listAllCrews lists the Crews of a namespace, those being deleted included.
func (r *MootReconciler) listAllCrews(ctx context.Context, namespace string) ([]kubemootv1alpha1.Crew, error) {
	list := &kubemootv1alpha1.CrewList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// deleteCrews deletes the Moot's Crews, then leaves the Moot running while they retire, and says so on
// the Ready condition. The Crew watch wakes the reconciler when the last Crew goes.
func (r *MootReconciler) deleteCrews(ctx context.Context, moot *kubemootv1alpha1.Moot, crews []kubemootv1alpha1.Crew) error {
	for i := range crews {
		if !crews[i].DeletionTimestamp.IsZero() {
			continue
		}
		if err := r.Delete(ctx, &crews[i]); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	base := moot.DeepCopy()
	if r.runsDoor() {
		if err := r.reconcileDoor(ctx, moot); err != nil {
			return err
		}
	}
	// The door's own Ready is replaced: while the deletion waits, that is what the Moot has to say.
	setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonDeletingCrews,
		fmt.Sprintf("Deleting the namespace's %d crew(s); the namespace and the Moot's data go after them.", len(crews)))
	if r.runsStore() {
		if err := r.reconcileStore(ctx, moot); err != nil {
			return err
		}
	}
	return r.patchStatus(ctx, moot, base)
}

// updateStatus writes the observed generation, the namespace's Crews and the conditions, and
// only when they differ from what is stored.
func (r *MootReconciler) updateStatus(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	crews, err := r.listCrews(ctx, moot.Status.Namespace)
	if err != nil {
		return err
	}
	base := moot.DeepCopy()
	moot.Status.ObservedGeneration = moot.Generation
	moot.Status.Crews = crews
	setMootConditions(moot, r.runsDoor(), r.runsStore())
	r.reportBus(moot)
	if err := r.reportPool(ctx, moot); err != nil {
		return err
	}
	reportPeers(moot)
	if err := r.reportArchetype(ctx, moot); err != nil {
		return err
	}
	budgetErr := r.reportBudget(ctx, moot, time.Now())
	var doorErr, storeErr error
	if r.runsDoor() {
		doorErr = r.reconcileDoor(ctx, moot)
	}
	if r.runsStore() {
		storeErr = r.reconcileStore(ctx, moot)
	}
	if err := r.patchStatus(ctx, moot, base); err != nil {
		return err
	}
	return errors.Join(doorErr, storeErr, budgetErr)
}

// patchStatus writes the status when it differs from what was stored.
func (r *MootReconciler) patchStatus(ctx context.Context, moot, base *kubemootv1alpha1.Moot) error {
	if equality.Semantic.DeepEqual(base.Status, moot.Status) {
		return nil
	}
	return client.IgnoreNotFound(r.Status().Patch(ctx, moot, client.MergeFrom(base)))
}

// listCrews returns the namespace's Crews by name, each with its lifetime.
func (r *MootReconciler) listCrews(ctx context.Context, namespace string) ([]kubemootv1alpha1.MootCrewStatus, error) {
	list := &kubemootv1alpha1.CrewList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	crews := make([]kubemootv1alpha1.MootCrewStatus, 0, len(list.Items))
	for i := range list.Items {
		if !list.Items[i].DeletionTimestamp.IsZero() {
			continue
		}
		crews = append(crews, kubemootv1alpha1.MootCrewStatus{
			Name:     list.Items[i].Name,
			Lifetime: string(list.Items[i].LifecycleMode()),
		})
	}
	sort.Slice(crews, func(i, j int) bool { return crews[i].Name < crews[j].Name })
	return crews, nil
}

// setMootConditions sets every condition Unknown with reason NotYetWired, except the ones the door
// sets (Ready and Authentication) when it runs. A section's piece replaces its entry here when it
// lands.
func setMootConditions(moot *kubemootv1alpha1.Moot, doorRuns, storeRuns bool) {
	for _, t := range mootConditionTypes {
		if doorRuns && (t == kubemootv1alpha1.MootConditionReady || t == kubemootv1alpha1.MootConditionAuthentication) {
			continue
		}
		if storeRuns && t == kubemootv1alpha1.MootConditionStore {
			continue
		}
		meta.SetStatusCondition(&moot.Status.Conditions, metav1.Condition{
			Type:               t,
			Status:             metav1.ConditionUnknown,
			Reason:             kubemootv1alpha1.MootReasonNotYetWired,
			Message:            mootNotYetWiredMessage,
			ObservedGeneration: moot.Generation,
		})
	}
}

// reportArchetype sets the ArchetypeResolved condition: which MootArchetype coordinates the Moot's crews, and,
// when the Moot names none, a recommendation to name one.
func (r *MootReconciler) reportArchetype(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	arch, choice, err := mootArchetypeWith(ctx, r.Client, moot)
	if err != nil {
		return fmt.Errorf("reading MootArchetype %s: %w", choice.Name, err)
	}
	setArchetypeCondition(&moot.Status.Conditions, moot.Generation, archetypeCondition(choice, arch != nil, "MootArchetype"))
	moot.Status.Archetype = resolvedArchetypeName(choice, arch != nil)
	return nil
}

// reportBus sets status.bus and the Bus condition from the state of the namespace's account.
func (r *MootReconciler) reportBus(moot *kubemootv1alpha1.Moot) {
	st, ok := r.Bus.Get(moot.Status.Namespace)
	if !ok {
		return
	}
	cond := metav1.Condition{Type: kubemootv1alpha1.MootConditionBus, Reason: st.Reason, Message: st.Message,
		ObservedGeneration: moot.Generation, Status: metav1.ConditionFalse}
	if st.Ready {
		cond.Status = metav1.ConditionTrue
		moot.Status.Bus = &kubemootv1alpha1.MootBusStatus{Account: st.Account,
			StorageCap:      resource.NewQuantity(st.Cap, resource.BinarySI),
			StorageReserved: resource.NewQuantity(st.Reserved, resource.BinarySI)}
	} else {
		moot.Status.Bus = nil
	}
	meta.SetStatusCondition(&moot.Status.Conditions, cond)
}

// mootForCrew maps an event of an object in a namespace to the Moot that owns the namespace: a
// namespace no Moot owns reconciles to nothing.
func mootForCrew(c client.Reader) handler.MapFunc {
	return func(ctx context.Context, obj client.Object) []ctrl.Request {
		return mootRequestOf(ctx, c, obj.GetNamespace())
	}
}

// crewListChanged passes the Crew events that change a Moot's status: a Crew appearing or
// going, and a Crew starting to delete. Anything else on a Crew, its status above all, leaves
// the list as it was.
var crewListChanged = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// SetupWithManager wires the controller, the Crew watch that keeps the list current, and the
// watches that change what the door is or says: the objects it owns, the tool servers and gateways
// whose accounts and credentials it reports on, another Moot that declares the same account name,
// the install CA, and KubemootConfig (a discussion gateway image bump).
func (r *MootReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Scheme = mgr.GetScheme()
	b := ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Moot{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&corev1.Secret{}, builder.WithPredicates(labelledInstallCALeaf())).
		Owns(&networkingv1.NetworkPolicy{}).
		Owns(&corev1.ConfigMap{}).
		Watches(&kubemootv1alpha1.Agent{}, handler.EnqueueRequestsFromMapFunc(mootForCrew(mgr.GetClient())),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&kubemootv1alpha1.Crew{}, handler.EnqueueRequestsFromMapFunc(mootForCrew(mgr.GetClient())),
			builder.WithPredicates(crewListChanged)).
		Watches(&kubemootv1alpha1.MCPServer{}, enqueueMootOfNamespaceObject(mgr.GetClient())).
		Watches(&kubemootv1alpha1.MCPGateway{}, enqueueMootOfNamespaceObject(mgr.GetClient())).
		Watches(&corev1.Namespace{}, r.enqueueMootsOfNamespace(mgr.GetClient())).
		Watches(&corev1.ResourceQuota{}, enqueueMootOfNamespaceObject(mgr.GetClient())).
		Watches(&corev1.Pod{}, enqueueMootOfNamespaceObject(mgr.GetClient()),
			builder.WithPredicates(mootWorkloadPodChanged())).
		Watches(&corev1.Secret{}, enqueueMootOfNamespaceObject(mgr.GetClient()),
			builder.WithPredicates(doorCredentialAppearsOrGoes())).
		Watches(&kubemootv1alpha1.Moot{}, enqueueMootsSharingAccounts(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// The MootArchetype a Moot runs on being installed or removed changes its ArchetypeResolved condition.
		Watches(&kubemootv1alpha1.MootArchetype{}, enqueueMootsOnMootArchetypeChange(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{}))
	if r.ConfigCache != nil {
		b = b.Watches(&kubemootv1alpha1.KubemootConfig{}, enqueueAllOnKubemootConfigChange(mgr.GetClient(), r.ConfigCache,
			func() client.ObjectList { return &kubemootv1alpha1.MootList{} }, "moot")).
			Watches(&corev1.Secret{}, enqueueMootsOnCA(mgr.GetClient()), builder.WithPredicates(caSecretPredicate(r.installCA()))).
			Watches(&corev1.Secret{}, enqueueMootsOnPullSecret(mgr.GetClient(), r.ConfigCache), builder.WithPredicates(sourceSecretPredicate()))
	}
	if r.Bus != nil {
		b = b.WatchesRawSource(source.Channel(r.Bus.Changed, mootOfNamespaceEvent(mgr.GetClient())))
	}
	if r.MeterChanged != nil {
		b = b.WatchesRawSource(source.Channel(r.MeterChanged, mootOfNamespaceEvent(mgr.GetClient())))
	}
	return b.Named("moot").Complete(r)
}

// installCA is the CA the reconciler's door is signed with, or nil with no gateway TLS.
func (r *MootReconciler) installCA() *InstallCA {
	if r.GatewayTLS == nil {
		return nil
	}
	return r.GatewayTLS.CA
}

// mootOfNamespaceEvent maps an event naming a namespace (a Namespace object) to the Moot that owns it.
func mootOfNamespaceEvent(c client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mootRequestOf(ctx, c, obj.GetName())
	})
}
