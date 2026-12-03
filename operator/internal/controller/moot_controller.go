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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/source"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// reasonDeletionHeld is the Ready reason of a Moot whose deletion waits for its Crews.
const reasonDeletionHeld = "DeletionHeld"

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
// section of the Moot and the door's address. Every namespace with a Crew has a Moot (the Crew
// reconciler makes the default one), so no Crew runs a gateway of its own.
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
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=agents,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete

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

	err := r.updateStatus(ctx, moot)
	if err != nil || !r.runsDoor() || r.GatewayTLS == nil {
		return ctrl.Result{}, err
	}
	// The door's certificate is checked and renewed in time, apart from any change to the Moot.
	return ctrl.Result{RequeueAfter: gatewayCertCheckEvery}, nil
}

// runsDoor reports whether the reconciler is wired with the install's door settings. Without
// them (a status-only test) it reports the Moot and builds no door.
func (r *MootReconciler) runsDoor() bool { return r.ConfigCache != nil }

// finalize is the cleanup hook of a deleted Moot. It holds the deletion while the namespace has
// Crews, as the default namespace cannot be deleted while it serves workloads: the door and the store
// keep serving the Crews, and a retiring Crew promotes its facts through the store. A Crew going
// wakes the Moot again. A namespace being deleted converges, since its Crews go with it. Then the door
// and the store are taken down; retainOnDelete (default true) keeps the Moot's data and its hash key.
func (r *MootReconciler) finalize(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	if !controllerutil.ContainsFinalizer(moot, mootFinalizer) {
		return nil
	}
	crews, err := r.listAllCrews(ctx, moot.Namespace)
	if err != nil {
		return err
	}
	if len(crews) > 0 {
		return r.holdDeletion(ctx, moot, crews)
	}
	if r.runsStore() {
		if err := r.removeStore(ctx, moot); err != nil {
			return err
		}
	}
	if r.runsDoor() {
		// The door's cluster-scoped RBAC has no owner to collect it. Its namespaced objects go with
		// the Moot, and the crews take their own gateways back when they see the Moot is gone.
		r.removeDoorRBAC(ctx, moot)
	}
	return client.IgnoreNotFound(removeFinalizer(ctx, r.Client, moot, mootFinalizer))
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

// holdDeletion keeps a Moot that is being deleted running while its namespace has Crews, and says so on
// the Ready condition. The Crew watch wakes the reconciler when the last Crew goes.
func (r *MootReconciler) holdDeletion(ctx context.Context, moot *kubemootv1alpha1.Moot, crews []kubemootv1alpha1.Crew) error {
	base := moot.DeepCopy()
	if r.runsDoor() {
		if err := r.reconcileDoor(ctx, moot); err != nil {
			return err
		}
	}
	// The door's own Ready is replaced: while the deletion is held, that is what the Moot has to say.
	setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonDeletionHeld,
		fmt.Sprintf("Deletion waits for the namespace's %d crew(s): delete them first.", len(crews)))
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
	crews, err := r.listCrews(ctx, moot.Namespace)
	if err != nil {
		return err
	}
	base := moot.DeepCopy()
	moot.Status.ObservedGeneration = moot.Generation
	moot.Status.Crews = crews
	setMootConditions(moot, r.runsDoor(), r.runsStore())
	r.reportBus(moot)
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
	return errors.Join(doorErr, storeErr)
}

// patchStatus writes the status when it differs from what was stored.
func (r *MootReconciler) patchStatus(ctx context.Context, moot, base *kubemootv1alpha1.Moot) error {
	if equality.Semantic.DeepEqual(base.Status, moot.Status) {
		return nil
	}
	return client.IgnoreNotFound(r.Status().Patch(ctx, moot, client.MergeFrom(base)))
}

// listCrews returns the namespace's Crews by name. Every Crew is standing today.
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
			Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding,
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

// reportBus sets status.bus and the Bus condition from the state of the namespace's account.
func (r *MootReconciler) reportBus(moot *kubemootv1alpha1.Moot) {
	st, ok := r.Bus.Get(moot.Namespace)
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

// mootForCrew maps a Crew event to the namespace's Moot, whether or not one exists: a missing
// Moot reconciles to nothing.
func mootForCrew(_ context.Context, obj client.Object) []ctrl.Request {
	return []ctrl.Request{{NamespacedName: types.NamespacedName{
		Namespace: obj.GetNamespace(),
		Name:      kubemootv1alpha1.MootName,
	}}}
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
		Watches(&kubemootv1alpha1.Agent{}, handler.EnqueueRequestsFromMapFunc(mootForCrew),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&kubemootv1alpha1.Crew{}, handler.EnqueueRequestsFromMapFunc(mootForCrew),
			builder.WithPredicates(crewListChanged)).
		Watches(&kubemootv1alpha1.MCPServer{}, enqueueMootOfNamespace()).
		Watches(&kubemootv1alpha1.MCPGateway{}, enqueueMootOfNamespace()).
		Watches(&kubemootv1alpha1.Moot{}, enqueueMootsSharingAccounts(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{}))
	if r.ConfigCache != nil {
		b = b.Watches(&kubemootv1alpha1.KubemootConfig{}, enqueueAllOnKubemootConfigChange(mgr.GetClient(), r.ConfigCache,
			func() client.ObjectList { return &kubemootv1alpha1.MootList{} }, "moot")).
			Watches(&corev1.Secret{}, enqueueMootsOnCA(mgr.GetClient()), builder.WithPredicates(caSecretPredicate(r.installCA())))
	}
	if r.Bus != nil {
		b = b.WatchesRawSource(source.Channel(r.Bus.Changed, &handler.EnqueueRequestForObject{}))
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
