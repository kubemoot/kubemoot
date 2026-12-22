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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"sigs.k8s.io/controller-runtime/pkg/handler"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

// busResync is how often the bus reconciler looks again, to re-mint credentials at two thirds of
// their life and to heal an asset someone removed.
const busResync = 6 * time.Hour

// BusReconciler gives each namespace that has a Crew or a Moot its NATS account, and gives each of
// the namespace's crews the streams, buckets and consumers its agents use. It is the only
// component that creates any of them: no agent-side user may. The reconcile key is the namespace.
type BusReconciler struct {
	client.Client
	Bus    *busacct.Manager
	Pool   *kubemootnats.Pool
	States *BusStates
}

// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews;agents;moots,verbs=get;list;watch

// Reconcile brings one namespace's account, assets and credentials up to date.
func (r *BusReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ns := req.Name
	crews, agents, moot, leaving, err := r.inventory(ctx, ns)
	if err != nil {
		return ctrl.Result{}, err
	}
	if idle(crews, len(leaving), moot) {
		return ctrl.Result{}, r.releaseOrLeave(ctx, ns, moot)
	}
	st, err := r.ensure(ctx, ns, crews, leaving, agents, moot)
	r.States.Set(ns, st)
	return busRequeue(ctx, err, "namespace", ns), nil
}

// busRequeue is when the bus reconcilers look again: a minute while the trust Secret is missing (its
// appearing triggers them sooner), 30 seconds after another failure, which it logs with kv, and busResync
// after success.
func busRequeue(ctx context.Context, err error, kv ...any) ctrl.Result {
	switch {
	case errors.Is(err, busacct.ErrNoTrust):
		return ctrl.Result{RequeueAfter: time.Minute}
	case err != nil:
		logf.FromContext(ctx).Info("The bus account is not ready", append(kv, "error", err.Error())...)
		return ctrl.Result{RequeueAfter: 30 * time.Second}
	}
	return ctrl.Result{RequeueAfter: busResync}
}

// idle reports whether a namespace has nothing that needs its account: no live crew, none being deleted
// (their finalizers still need it), and no Moot or one that is being deleted. A Moot that is not being
// deleted keeps the account even with no crew.
func idle(crews []kubemootv1alpha1.Crew, terminating int, moot *kubemootv1alpha1.Moot) bool {
	return len(crews) == 0 && terminating == 0 && (moot == nil || !moot.DeletionTimestamp.IsZero())
}

// releaseOrLeave handles an idle namespace. With no Moot its account is dropped. A Moot being deleted with
// no crew left is purging its account itself, in order (every stream and bucket, then the account), so the
// account is neither made again under it nor dropped before its streams are deleted.
func (r *BusReconciler) releaseOrLeave(ctx context.Context, ns string, moot *kubemootv1alpha1.Moot) error {
	if moot == nil {
		return r.release(ctx, ns)
	}
	return nil
}

// inventory lists what the namespace holds: its crews that are not being deleted, its agents, its Moot,
// and the names of the crews that are being deleted (their finalizers still need the account to remove their assets).
func (r *BusReconciler) inventory(ctx context.Context, ns string) (
	[]kubemootv1alpha1.Crew, []kubemootv1alpha1.Agent, *kubemootv1alpha1.Moot, []string, error) {
	// A namespace that is going still has crews whose finalizers remove their assets from its account, and they
	// need it: the account is dropped only when no crew is left, not when the namespace starts to terminate.
	var crewList kubemootv1alpha1.CrewList
	if err := r.List(ctx, &crewList, client.InNamespace(ns)); err != nil {
		return nil, nil, nil, nil, err
	}
	var agentList kubemootv1alpha1.AgentList
	if err := r.List(ctx, &agentList, client.InNamespace(ns)); err != nil {
		return nil, nil, nil, nil, err
	}
	moot, err := mootOf(ctx, r.Client, ns)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	crews := crewList.Items[:0:0]
	var leaving []string
	for i := range crewList.Items {
		if crewList.Items[i].DeletionTimestamp.IsZero() {
			crews = append(crews, crewList.Items[i])
		} else {
			leaving = append(leaving, crewList.Items[i].Name)
		}
	}
	return crews, kubemootv1alpha1.LiveAgents(agentList.Items), moot, leaving, nil
}

// ensureCluster creates the assets of the KUBEMOOT account: what the placement service, the
// scheduler and the door's token store share across namespaces.
func (r *BusReconciler) ensureCluster(ctx context.Context) error {
	if _, err := r.Bus.EnsureAccount(ctx, natsaccounts.KubemootAccountName, 0); err != nil {
		return err
	}
	nc, err := r.Pool.Cluster().Connection()
	if err != nil {
		return fmt.Errorf("connecting to the KUBEMOOT account: %w", err)
	}
	if err = natsaccounts.EnsureClusterAssets(ctx, nc, r.Bus.Cluster); err != nil {
		r.pushAgainIfRefused(natsaccounts.KubemootAccountName, err)
		return err
	}
	var errs []error
	for _, comp := range mesh.ClusterComponents {
		_, err = r.Bus.EnsureCreds(ctx, ClusterComponentUser(r.Bus.OperatorNamespace, comp))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// release drops the account of a namespace that has no crew and no Moot, with the data in it.
func (r *BusReconciler) release(ctx context.Context, ns string) error {
	namespaces, err := r.Bus.Namespaces(ctx)
	if err != nil {
		return err
	}
	for _, n := range namespaces {
		if n == ns {
			if err = r.Bus.DeleteNamespace(ctx, ns); err != nil && !errors.Is(err, busacct.ErrNoTrust) {
				return err
			}
			if err = r.dropMootStoreCreds(ctx, ns); err != nil {
				return err
			}
			logf.FromContext(ctx).Info("Dropped the bus account of a namespace with no crew and no Moot", "namespace", ns)
		}
	}
	r.States.Forget(ns)
	return nil
}

func storageCap(moot *kubemootv1alpha1.Moot) int64 {
	if moot == nil || moot.Spec.Bus == nil || moot.Spec.Bus.StorageCap == nil {
		return 0
	}
	return moot.Spec.Bus.StorageCap.Value()
}

// ensure does the work of one namespace and reports the state it reached. leaving names the crews being deleted.
func (r *BusReconciler) ensure(ctx context.Context, ns string, crews []kubemootv1alpha1.Crew, leaving []string,
	agents []kubemootv1alpha1.Agent, moot *kubemootv1alpha1.Moot,
) (BusState, error) {
	st := BusState{Reason: BusReasonPending, Message: "the account is being set up"}
	acc, err := r.Bus.EnsureAccount(ctx, ns, storageCap(moot))
	if errors.Is(err, busacct.ErrNoTrust) {
		st.Reason, st.Message = BusReasonTrustMissing, err.Error()
		return st, err
	}
	if err != nil {
		st.Reason, st.Message = busFailure(err)
		return st, err
	}
	st.Account, st.Cap = acc.Public, storageCap(moot)
	if err = r.ensureCluster(ctx); err != nil {
		st.Reason, st.Message = busFailure(err)
		return st, err
	}
	if st.Cap == 0 {
		st.Cap = r.Bus.DefaultCap
	}
	held := len(crews) + len(leaving) // a crew being deleted holds its storage until it is gone
	st.Reserved = natsaccounts.NamespaceReserved() + int64(held)*r.Bus.Limits.CrewReserved()
	if moot != nil && mootKeepsStore(moot) {
		st.Reserved += natsaccounts.MootStoreReserved(held)
	}
	if err = r.ensureAssets(ctx, ns, crews, leaving, agents, moot); err != nil {
		r.pushAgainIfRefused(ns, err)
		st.Reason, st.Message = busFailure(err)
		return st, err
	}
	st.Ready, st.Reason = true, BusReasonIsolated
	st.Message = fmt.Sprintf("the namespace has its own NATS account; %s reserve%s %s of %s",
		crewCount(held), pluralS(held != 1), binarySize(st.Reserved), binarySize(st.Cap))
	return st, nil
}

// busFailure is the Bus condition's reason and message for an error of the account's set-up. Work that
// has not happened yet (the account's key not made, a stream or bucket not created, the server not
// answering yet) is the account Pending: a state the next pass finds changed, not a failure. Anything
// else, or an error with one failure among the pending ones, is AccountFailed.
func busFailure(err error) (reason, message string) {
	if waitsOnState(err) {
		return BusReasonPending, "the account is being set up: " + err.Error()
	}
	return BusReasonFailed, err.Error()
}

// waitsOnState reports whether every cause in err is something the bus has yet to create or reach. An
// account that has no JetStream because its cap does not fit is not: that cause is permanent.
func waitsOnState(err error) bool {
	if err == nil || errors.Is(err, errNoJetStream) {
		return false
	}
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			if inner != nil && !waitsOnState(inner) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return waitsOnState(e.Unwrap())
	}
	return errors.Is(err, busacct.ErrNoAccount) || errors.Is(bus.AsNotReady(err), bus.ErrNotReady)
}

// crewCount is "1 crew" or "3 crews".
func crewCount(n int) string {
	if n == 1 {
		return "1 crew"
	}
	return fmt.Sprintf("%d crews", n)
}

// pluralS is the verb ending for a plural subject: "reserve" for crews, "reserves" for one crew.
func pluralS(plural bool) string {
	if plural {
		return ""
	}
	return "s"
}

// binarySize writes a size in the largest binary unit it reaches ("964 MiB", "3 GiB", "1.5 GiB"),
// with at most one decimal; below 1 KiB it is plain bytes.
func binarySize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	value := strconv.FormatFloat(float64(n)/float64(div), 'f', 1, 64)
	return strings.TrimSuffix(value, ".0") + " " + string("KMGTPE"[exp]) + "iB"
}

func (r *BusReconciler) ensureAssets(ctx context.Context, ns string, crews []kubemootv1alpha1.Crew, leaving []string,
	agents []kubemootv1alpha1.Agent, moot *kubemootv1alpha1.Moot) error {
	nc, err := r.Pool.In(ns).Connection()
	if err != nil {
		return fmt.Errorf("connecting to the account: %w", err)
	}
	if err = natsaccounts.EnsureNamespaceAssets(ctx, nc); err != nil {
		return explainNoJetStream(err)
	}
	if err = r.Bus.StorageSeen(ctx, ns); err != nil {
		return err
	}
	errs := make([]error, 0, len(crews)*2+len(agents)+1)
	for i := range crews {
		crew := &crews[i]
		errs = append(errs, natsaccounts.EnsureCrewAssets(ctx, nc, ns, crew.Name, r.Bus.Limits))
		errs = append(errs, r.ensureCrewCreds(ctx, crew))
	}
	for i := range agents {
		errs = append(errs, r.ensureAgent(ctx, nc, &agents[i]))
	}
	if moot != nil {
		errs = append(errs, r.ensureMootDoorCreds(ctx, ns, crews, moot))
		if mootKeepsStore(moot) {
			errs = append(errs, r.ensureMootStore(ctx, nc, ns, liveCrewNames(crews), leaving))
		} else {
			errs = append(errs, r.dropMootStoreCreds(ctx, ns))
		}
	}
	errs = append(errs, r.ensureServiceCreds(ctx, ns, crews))
	return errors.Join(errs...)
}

// pushAgainIfRefused has the next pass push an account that has no JetStream: the server looks for room for an account
// only when it receives it, so one that was refused would stay without storage after room appears.
func (r *BusReconciler) pushAgainIfRefused(account string, err error) {
	if natsaccounts.NoJetStream(err) {
		r.Bus.PushAgain(account)
	}
}

// errNoJetStream marks the cause that waiting does not cure: the server gave the account no JetStream.
var errNoJetStream = errors.New("JetStream is not enabled for the account")

// explainNoJetStream turns the server's silence into the cause a person can act on. A server enables
// JetStream for an account only when the account's cap fits in what is left of the server's file store
// after every other account's cap, so an account whose cap does not fit has no JetStream and its
// API calls get no answer.
func explainNoJetStream(err error) error {
	if natsaccounts.NoJetStream(err) {
		return fmt.Errorf("%w: its storage cap, added to the caps of the other "+
			"accounts, does not fit in the server's file store; lower spec.bus.storageCap or nats.bus.defaultStorageCap, "+
			"or give the NATS server a larger volume: %w", errNoJetStream, err)
	}
	return err
}

// ensureMootDoorCreds mints the credential of the Moot's door, which serves every crew of the namespace.
func (r *BusReconciler) ensureMootDoorCreds(ctx context.Context, ns string, crews []kubemootv1alpha1.Crew,
	moot *kubemootv1alpha1.Moot) error {
	_, err := r.Bus.EnsureCreds(ctx, MootDoorUser(ns, liveCrewNames(crews), moot))
	return err
}

// ensureCrewCreds mints the credential of the crew's fitness runs. The crew's door is the Moot's, which has
// a credential of its own.
func (r *BusReconciler) ensureCrewCreds(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	_, err := r.Bus.EnsureCreds(ctx, CrewComponentUser(crew.Namespace, crew.Name, mesh.ComponentFitness, crew))
	return err
}

// ensureServiceCreds mints a user for each MCPServer that asked for a NATS profile, and for each
// RAGSource that reads a bucket. Each user holds its profile on one crew's assets, or one bucket.
func (r *BusReconciler) ensureServiceCreds(ctx context.Context, ns string, crews []kubemootv1alpha1.Crew) error {
	var servers kubemootv1alpha1.MCPServerList
	if err := r.List(ctx, &servers, client.InNamespace(ns)); err != nil {
		return err
	}
	var sources kubemootv1alpha1.RAGSourceList
	if err := r.List(ctx, &sources, client.InNamespace(ns)); err != nil {
		return err
	}
	known := crewBuckets(ns, crews)
	crewNames := liveCrewNames(crews)
	var errs []error
	for i := range servers.Items {
		s := &servers.Items[i]
		profile, crew, ok := natsAccessOf(s, crewNames)
		if _, exists := known[crew]; !ok || !exists {
			// A server names the crew its profile is granted on; a crew that does not exist in the namespace
			// grants nothing, so an MCP server author cannot name any crew's assets but one that is there.
			continue
		}
		u := CrewComponentUser(ns, crew, profile, s)
		u.Name = busacct.SecretName(busacct.ClassMCP, s.Name)
		u.Spec.Name = fmt.Sprintf("%s/%s/mcp/%s", ns, crew, s.Name)
		_, err := r.Bus.EnsureCreds(ctx, u)
		errs = append(errs, err)
	}
	for i := range sources.Items {
		rs := &sources.Items[i]
		if rs.Spec.Source.NatsKV == nil || !readableBucket(known, rs.Spec.Source.NatsKV.Bucket) {
			continue
		}
		_, err := r.Bus.EnsureCreds(ctx, busacct.ComponentUser{Account: ns, Namespace: ns,
			Name: busacct.SecretName(busacct.ClassIndexer, rs.Name), Owner: rs,
			Spec: natsaccounts.UserSpec{Name: fmt.Sprintf("%s/indexer/%s", ns, rs.Name), Tags: []string{"component:indexer"},
				Permissions: mesh.IndexerPermissions(rs.Name, rs.Spec.Source.NatsKV.Bucket)}})
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// crewBuckets maps each crew of the namespace to the buckets an indexing Job may read: its resumes.
func crewBuckets(ns string, crews []kubemootv1alpha1.Crew) map[string][]string {
	out := make(map[string][]string, len(crews))
	for i := range crews {
		id := crewIdentity(ns, crews[i].Name)
		out[crews[i].Name] = []string{id.ResumesBucket()}
	}
	return out
}

func readableBucket(known map[string][]string, bucket string) bool {
	for _, buckets := range known {
		if slices.Contains(buckets, bucket) {
			return true
		}
	}
	return false
}

// ensureAgent makes the agent's durable consumers and mints its credentials. An Agent outside a
// Crew has no crew's assets and gets nothing: its pod waits, and says so.
func (r *BusReconciler) ensureAgent(ctx context.Context, nc *nats.Conn, agent *kubemootv1alpha1.Agent) error {
	if agent.Labels[labelCrew] == "" {
		return nil
	}
	id := agentIdentity(agent)
	var errs []error
	errs = append(errs, natsaccounts.EnsureAgentConsumers(ctx, nc, id))
	for _, comp := range mesh.AgentComponents {
		_, err := r.Bus.EnsureCreds(ctx, AgentComponentUser(id, comp, agent))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// SetupWithManager keys the controller by namespace: any Crew, Agent or Moot change reconciles its
// namespace, and so does the namespace itself.
func (r *BusReconciler) SetupWithManager(mgr ctrl.Manager) error {
	byNamespace := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: o.GetNamespace()}}}
	})
	// A Moot is cluster scoped: it reconciles the namespace it owns.
	byMootNamespace := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		moot, ok := o.(*kubemootv1alpha1.Moot)
		if !ok || moot.Status.Namespace == "" {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: moot.Status.Namespace}}}
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Namespace{}, builder.WithPredicates(namespaceTerminating)).
		Watches(&kubemootv1alpha1.Crew{}, byNamespace, builder.WithPredicates(crewListChanged)).
		Watches(&kubemootv1alpha1.Agent{}, byNamespace, builder.WithPredicates(agentAddedOrRemoved)).
		Watches(&kubemootv1alpha1.Moot{}, byMootNamespace, builder.WithPredicates(mootSpecChanged)).
		Watches(&kubemootv1alpha1.MCPServer{}, byNamespace, builder.WithPredicates(natsAccessChanged)).
		Watches(&kubemootv1alpha1.RAGSource{}, byNamespace, builder.WithPredicates(natsAccessChanged)).
		Named("bus").
		Complete(r)
}

// mootKeepsStore reports whether the Moot's durable store is the NATS one, whose assets and user the operator makes.
func mootKeepsStore(moot *kubemootv1alpha1.Moot) bool {
	return moot.Spec.Store == nil || moot.Spec.Store.Backend == "" ||
		moot.Spec.Store.Backend == kubemootv1alpha1.MootStoreBackendNATS
}

// ensureMootStore makes the store's streams and buckets in the namespace's account, for each crew, and mints the
// store's credential: the store binds what the operator made and creates nothing. The retirement of a crew
// in leaving still has the store move its facts to the Moot, so what the store keeps for it, and the store's right to
// read it, last until the Crew is gone.
func (r *BusReconciler) ensureMootStore(ctx context.Context, nc *nats.Conn, ns string,
	crews, leaving []string) error {
	if err := natsaccounts.EnsureMootStoreAssets(ctx, nc, crews, leaving); err != nil {
		return explainNoJetStream(err)
	}
	_, err := r.Bus.EnsureCreds(ctx, MootStoreUser(ns, r.Bus.OperatorNamespace, slices.Concat(crews, leaving)))
	return err
}

// dropMootStoreCreds removes the store's credential Secret of a namespace that keeps no store (the Secret is in the
// operator's namespace, so no owner reference removes it).
func (r *BusReconciler) dropMootStoreCreds(ctx context.Context, ns string) error {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: MootStoreSecretName(ns), Namespace: r.Bus.OperatorNamespace}}
	return client.IgnoreNotFound(r.Delete(ctx, secret))
}
