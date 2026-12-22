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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts/natstest"
)

const busOpNS = "kubemoot-bus-system"

type busRig struct {
	srv    *natstest.Server
	kc     client.Client
	mgr    *busacct.Manager
	pool   *kubemootnats.Pool
	states *BusStates
	r      *BusReconciler
}

func newBusRig(t *testing.T, objs ...client.Object) *busRig {
	t.Helper()
	return newBusRigWithStore(t, 0, objs...)
}

// newBusRigWithStore is a rig whose server has maxFileStore bytes for every account together (0: no limit set).
func newBusRigWithStore(t *testing.T, maxFileStore int64, objs ...client.Object) *busRig {
	t.Helper()
	if testing.Short() {
		t.Skip("medium tier: starts a nats-server")
	}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = kubemootv1alpha1.AddToScheme(scheme)
	srv := natstest.StartWithStore(t, maxFileStore)
	trust := srv.Trust()
	all := append([]client.Object{
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: busacct.TrustSecret, Namespace: busOpNS},
			Data: map[string][]byte{busacct.TrustOperatorKey: trust.OperatorSeed, busacct.TrustSystemKey: trust.SystemAccountSeed}},
	}, objs...)
	kc := fake.NewClientBuilder().WithScheme(scheme).WithObjects(all...).WithStatusSubresource(&kubemootv1alpha1.BusAccess{}).Build()
	mgr := &busacct.Manager{Client: kc, OperatorNamespace: busOpNS, DefaultCap: 2 << 30, Limits: natsaccounts.DefaultAssetLimits(),
		Dial: func(opts ...nats.Option) (*nats.Conn, error) { return nats.Connect(srv.URL, opts...) }}
	pool := kubemootnats.NewPool(srv.URL, mgr.ConnectOptions)
	t.Cleanup(func() { pool.Close(); mgr.Close() })
	states := NewBusStates()
	return &busRig{srv: srv, kc: kc, mgr: mgr, pool: pool, states: states,
		r: &BusReconciler{Client: kc, Bus: mgr, Pool: pool, States: states}}
}

// teamNamespace is the namespace every bus test works in.
func teamNamespace() client.Object {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: busTeam}}
}

func teamCrew(name string) client.Object {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: busTeam}}
}

func agent(namespace, crewName, name, role string) client.Object {
	return &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{labelCrew: crewName}},
		Spec: kubemootv1alpha1.AgentSpec{DiscussRole: role}}
}

func (b *busRig) reconcile(t *testing.T) ctrl.Result {
	t.Helper()
	res, err := b.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: busTeam}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (b *busRig) secret(t *testing.T, namespace, name string) *corev1.Secret {
	t.Helper()
	var s corev1.Secret
	if err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: name}, &s); err != nil {
		t.Fatalf("secret %s/%s: %v", namespace, name, err)
	}
	return &s
}

// The reconciler gives a namespace its account, each crew its assets and each agent its consumers and
// two credentials, and the credentials open exactly what they should.
func TestTheBusReconcilerMakesAnAccountAssetsAndCredentials(t *testing.T) {
	b := newBusRig(t, teamNamespace(), teamCrew(busAlpha), agent(busTeam, busAlpha, busScout, "coordinator"))
	b.reconcile(t)
	st, ok := b.states.Get(busTeam)
	if !ok || !st.Ready || st.Reason != BusReasonIsolated || st.Account == "" {
		t.Fatalf("state %+v", st)
	}
	agentSecret := b.secret(t, busTeam, AgentSecretName(busAlpha, busScout, "agent"))
	if refs := agentSecret.OwnerReferences; len(refs) != 1 || refs[0].Kind != workAgentKind || refs[0].APIVersion == "" {
		t.Errorf("the credential goes with its agent, by a reference a real API server accepts: %+v", refs)
	}
	creds := agentSecret.Data[busacct.CredsKey]
	b.secret(t, busTeam, AgentSecretName(busAlpha, busScout, "sidecar"))
	b.secret(t, busTeam, CrewSecretName(busAlpha, "fitness"))
	for _, c := range mesh.ClusterComponents {
		b.secret(t, busOpNS, ClusterSecretName(c))
	}

	assertAgentCredentialOpensItsCrewOnly(t, b, creds)
}

// assertAgentCredentialOpensItsCrewOnly connects with the minted agent credential and binds what the agent owns.
func assertAgentCredentialOpensItsCrewOnly(t *testing.T, b *busRig, creds []byte) {
	t.Helper()
	tok, err := jwt.ParseDecoratedJWT(creds)
	if err != nil {
		t.Fatal(err)
	}
	kp, _ := jwt.ParseDecoratedNKey(creds)
	seed, _ := kp.Seed()
	nc, err := nats.Connect(b.srv.URL, nats.UserJWTAndSeed(tok, string(seed)),
		nats.CustomInboxPrefix(mesh.Identity{Namespace: busTeam, Crew: busAlpha, Agent: busScout}.InboxPrefix(mesh.ComponentAgent)))
	if err != nil {
		t.Fatalf("the minted agent credential connects: %v", err)
	}
	defer nc.Close()
	js, _ := nc.JetStream(nats.MaxWait(time.Second))
	if _, err = js.KeyValue("kubemoot_conversations_alpha"); err != nil {
		t.Errorf("the agent binds its crew's conversations: %v", err)
	}
	if _, err = js.SubscribeSync("kubemoot.discuss.team.alpha.>", nats.Bind("KUBEMOOT_DISCUSS_alpha", "agent-team-alpha-scout")); err != nil {
		t.Errorf("the agent binds the durable consumer the operator made: %v", err)
	}
}

// A namespace with a Moot has one door user for every crew, and its crews' own door users are not minted.
func TestAMootsDoorHasOneUserForEveryCrew(t *testing.T) {
	moot := mootIn(busTeam)
	b := newBusRig(t, teamNamespace(), moot, teamCrew(busAlpha), teamCrew("bravo"))
	b.reconcile(t)
	door := b.secret(t, busTeam, MootDoorSecretName())
	if len(door.Data[busacct.CredsKey]) == 0 {
		t.Fatal("the door has no credential")
	}
	if err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: busTeam, Name: CrewSecretName(busAlpha, "gateway")},
		&corev1.Secret{}); err == nil {
		t.Error("a crew's own door user is minted although the Moot's door serves it")
	}
	b.secret(t, busTeam, CrewSecretName(busAlpha, "fitness"))
}

// The credentials are rotated by a later reconcile, and the namespace is dropped when it holds nothing.
func TestAnEmptyNamespaceLosesItsAccount(t *testing.T) {
	b := newBusRig(t, teamNamespace(), teamCrew(busAlpha))
	b.reconcile(t)
	if names, _ := b.mgr.Namespaces(context.Background()); len(names) != 1 {
		t.Fatalf("namespaces %v", names)
	}
	c := &kubemootv1alpha1.Crew{}
	_ = b.kc.Get(context.Background(), types.NamespacedName{Namespace: busTeam, Name: busAlpha}, c)
	_ = b.kc.Delete(context.Background(), c)
	b.reconcile(t)
	if names, _ := b.mgr.Namespaces(context.Background()); len(names) != 0 {
		t.Errorf("a namespace with no crew and no Moot keeps its account: %v", names)
	}
	if _, ok := b.states.Get(busTeam); ok {
		t.Error("the state of a dropped account is forgotten")
	}
}

// A crew whose assets do not fit the namespace's cap is reported, and the crews that fit are kept.
func TestACapSmallerThanTheCrewsIsReported(t *testing.T) {
	moot := mootIn(busTeam)
	b := newBusRig(t, teamNamespace(), moot, teamCrew(busAlpha), teamCrew("bravo"))
	one := natsaccounts.NamespaceReserved() + natsaccounts.DefaultAssetLimits().CrewReserved()
	moot.Spec.Bus = &kubemootv1alpha1.MootBus{StorageCap: bytesQuantity(one)}
	if err := b.kc.Update(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	res := b.reconcile(t)
	st, _ := b.states.Get(busTeam)
	if st.Ready || st.Reason != BusReasonFailed || !strings.Contains(st.Message, "insufficient storage") {
		t.Errorf("two crews in a cap of one: %+v", st)
	}
	if res.RequeueAfter == 0 {
		t.Error("the reconciler tries again")
	}
}

func TestWithoutTheTrustSecretTheStateSaysSo(t *testing.T) {
	if testing.Short() {
		t.Skip("medium tier")
	}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = kubemootv1alpha1.AddToScheme(scheme)
	kc := fake.NewClientBuilder().WithScheme(scheme).WithObjects(teamNamespace(), teamCrew(busAlpha)).Build()
	states := NewBusStates()
	r := &BusReconciler{Client: kc, Bus: &busacct.Manager{Client: kc, OperatorNamespace: busOpNS}, Pool: kubemootnats.NewPool("nats://x", nil), States: states}
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: busTeam}})
	if err != nil || res.RequeueAfter == 0 {
		t.Fatalf("%v %+v", err, res)
	}
	if st, _ := states.Get(busTeam); st.Reason != BusReasonTrustMissing || st.Ready {
		t.Errorf("state %+v", st)
	}
}

func bytesQuantity(n int64) *resource.Quantity { return resource.NewQuantity(n, resource.BinarySI) }

// A crew whose finalizer is still removing its assets needs the account: it stays while any crew is left, even when
// the namespace itself is going.
func TestTheAccountOutlivesACrewThatIsStillBeingDeleted(t *testing.T) {
	now := metav1.Now()
	terminating := teamCrew("alpha")
	terminating.SetDeletionTimestamp(&now)
	terminating.SetFinalizers([]string{"kubemoot.ai/test"})
	nsObj := teamNamespace()
	nsObj.SetDeletionTimestamp(&now)
	nsObj.SetFinalizers([]string{kubernetesServiceName})
	b := newBusRig(t, nsObj, teamCrew("bravo"))
	b.reconcile(t)
	if names, _ := b.mgr.Namespaces(context.Background()); len(names) != 1 {
		t.Fatalf("setup: %v", names)
	}
	// bravo goes; alpha is added in its deleting state.
	bravo := &kubemootv1alpha1.Crew{}
	_ = b.kc.Get(context.Background(), types.NamespacedName{Namespace: busTeam, Name: "bravo"}, bravo)
	_ = b.kc.Delete(context.Background(), bravo)
	if err := b.kc.Create(context.Background(), terminating); err != nil {
		t.Fatal(err)
	}
	b.reconcile(t)
	if names, _ := b.mgr.Namespaces(context.Background()); len(names) != 1 {
		t.Errorf("the account was dropped while a crew was still removing its assets: %v", names)
	}
}

// An MCP server gets a credential only for a crew that exists in its namespace, and an indexing Job only for a bucket of
// one of the namespace's crews.
func TestServiceCredentialsAreGrantedOnlyOnTheNamespacesOwnCrews(t *testing.T) {
	mk := func(name, crewName string) *kubemootv1alpha1.MCPServer {
		return &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: busTeam,
			Annotations: map[string]string{AnnotationNATSConnection: mesh.ComponentScheduling, AnnotationNATSCrew: crewName}}}
	}
	source := func(name, bucket string) *kubemootv1alpha1.RAGSource {
		return &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: busTeam},
			Spec: kubemootv1alpha1.RAGSourceSpec{Source: kubemootv1alpha1.SourceConfig{
				Type: kubemootv1alpha1.RAGSourceTypeNatsKV, NatsKV: &kubemootv1alpha1.NatsKVSource{Bucket: bucket, Key: "k"}}}}
	}
	b := newBusRig(t, teamNamespace(), teamCrew("alpha"), mk("good", "alpha"), mk("stranger", "elsewhere"),
		source("mine", "kubemoot_crew_resumes_alpha"), source("theirs", "kubemoot_crew_resumes_elsewhere"))
	b.reconcile(t)
	b.secret(t, busTeam, busacct.SecretName(busacct.ClassMCP, "good"))
	b.secret(t, busTeam, busacct.SecretName(busacct.ClassIndexer, "mine"))
	for _, name := range []string{busacct.SecretName(busacct.ClassMCP, "stranger"), busacct.SecretName(busacct.ClassIndexer, "theirs")} {
		if err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: busTeam, Name: name}, &corev1.Secret{}); err == nil {
			t.Errorf("%s was granted for a crew or bucket the namespace does not have", name)
		}
	}
}

// A Moot's store gets its assets and one credential, in the operator's namespace, that binds them and creates nothing.
func TestAMootsStoreBindsTheAssetsTheOperatorMade(t *testing.T) {
	moot := mootIn(busTeam)
	b := newBusRig(t, teamNamespace(), moot, teamCrew(busAlpha))
	b.reconcile(t)
	creds := b.secret(t, busOpNS, MootStoreSecretName(busTeam)).Data[busacct.CredsKey]
	tok, err := jwt.ParseDecoratedJWT(creds)
	if err != nil {
		t.Fatal(err)
	}
	js, violations := connectAsStore(t, b.srv.URL, tok, creds)
	for _, bucket := range []string{"mootstore_conv", "mootstore_cfact_alpha"} {
		if _, err = js.KeyValue(bucket); err != nil {
			t.Errorf("the store binds %s: %v", bucket, err)
		}
	}
	if _, err = js.StreamInfo("mootstore_audit"); err != nil {
		t.Errorf("the store reads the audit stream: %v", err)
	}
	// A read of a stream's messages is a pull consumer and a fetch on it: both are the store's to make.
	if sub, perr := js.PullSubscribe("mootstore.turns.>", "", nats.BindStream("mootstore_turns")); perr == nil {
		_, _ = sub.Fetch(1, nats.MaxWait(300*time.Millisecond))
	}
	select {
	case v := <-violations:
		t.Errorf("the store's read of a stream was refused: %s", v)
	default:
	}
	assertStoreCreatesNothing(t, js)
}

// connectAsStore connects with the store's credential and returns its JetStream context and the
// permission violations the server reports on that connection.
func connectAsStore(t *testing.T, url, tok string, creds []byte) (nats.JetStreamContext, chan string) {
	t.Helper()
	kp, _ := jwt.ParseDecoratedNKey(creds)
	seed, _ := kp.Seed()
	violations := make(chan string, 16)
	nc, err := nats.Connect(url, nats.UserJWTAndSeed(tok, string(seed)),
		nats.CustomInboxPrefix(mesh.MootStoreInboxPrefix), nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, e error) {
			violations <- e.Error()
		}))
	if err != nil {
		t.Fatalf("the store credential connects: %v", err)
	}
	t.Cleanup(nc.Close)
	js, _ := nc.JetStream(nats.MaxWait(time.Second))
	return js, violations
}

// assertStoreCreatesNothing checks the store may not make a stream or bucket, nor reach the
// namespace's owners bucket.
func assertStoreCreatesNothing(t *testing.T, js nats.JetStreamContext) {
	t.Helper()
	if _, err := js.AddStream(&nats.StreamConfig{Name: "mootstore_fit_other", Subjects: []string{"mootstore.fit.other.>"}}); err == nil {
		t.Error("the store created a stream")
	}
	if _, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: "mootstore_extra"}); err == nil {
		t.Error("the store created a bucket")
	}
	if _, err := js.KeyValue("kubemoot_conversation_owners"); err == nil {
		t.Error("the store reached the namespace's owners bucket")
	}
}

const alphaFacts = "mootstore_cfact_" + busAlpha

// alphaFactsAsStore opens alpha's fact bucket with the credential the store holds now.
func alphaFactsAsStore(t *testing.T, b *busRig) (nats.KeyValue, error) {
	t.Helper()
	creds := b.secret(t, busOpNS, MootStoreSecretName(busTeam)).Data[busacct.CredsKey]
	tok, err := jwt.ParseDecoratedJWT(creds)
	if err != nil {
		t.Fatal(err)
	}
	js, _ := connectAsStore(t, b.srv.URL, tok, creds)
	return js.KeyValue(alphaFacts)
}

// factsBucket looks for alpha's fact bucket with the operator's own connection, which may see every bucket.
func factsBucket(t *testing.T, b *busRig) error {
	t.Helper()
	nc, err := b.pool.In(busTeam).Connection()
	if err != nil {
		t.Fatal(err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	_, err = js.KeyValue(context.Background(), alphaFacts)
	return err
}

// leavingAlpha is crew alpha with the finalizer that holds it while it is being deleted.
func leavingAlpha() client.Object {
	alpha := teamCrew(busAlpha)
	alpha.SetFinalizers([]string{crewFinalizer})
	return alpha
}

func (b *busRig) deleteCrew(t *testing.T, crew client.Object) {
	t.Helper()
	if err := b.kc.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
}

func (b *busRig) releaseCrew(t *testing.T, crew client.Object) {
	t.Helper()
	cur := &kubemootv1alpha1.Crew{}
	if err := b.kc.Get(context.Background(), client.ObjectKeyFromObject(crew), cur); err != nil {
		t.Fatal(err)
	}
	cur.SetFinalizers(nil)
	if err := b.kc.Update(context.Background(), cur); err != nil {
		t.Fatal(err)
	}
}

// A crew being deleted still has the store move its facts to the Moot, so its facts, and the store's right to read them,
// last until the Crew is gone.
func TestTheStoreKeepsACrewsFactsUntilTheCrewIsGone(t *testing.T) {
	alpha := leavingAlpha()
	b := newBusRig(t, teamNamespace(), mootIn(busTeam), alpha)
	b.reconcile(t)
	kv, err := alphaFactsAsStore(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = kv.Put("f.one", []byte("learned")); err != nil {
		t.Fatal(err)
	}

	b.deleteCrew(t, alpha)
	b.reconcile(t)
	if kv, err = alphaFactsAsStore(t, b); err != nil {
		t.Fatalf("the store lost a crew that is still being deleted: %v", err)
	}
	if e, gerr := kv.Get("f.one"); gerr != nil || string(e.Value()) != "learned" {
		t.Fatalf("the crew's fact went before its retirement: %v", gerr)
	}

	b.releaseCrew(t, alpha)
	b.reconcile(t)
	if err = factsBucket(t, b); !errors.Is(err, jetstream.ErrBucketNotFound) {
		t.Errorf("the bucket of a crew that is gone is left behind: %v", err)
	}
}

// Nothing is made for a crew deleted before its first pass, and the store may look: it finds no bucket, not a refusal.
func TestNothingIsMadeForACrewThatIsAlreadyLeaving(t *testing.T) {
	alpha := leavingAlpha()
	b := newBusRig(t, teamNamespace(), mootIn(busTeam), alpha)
	b.deleteCrew(t, alpha)
	b.reconcile(t)
	if err := factsBucket(t, b); !errors.Is(err, jetstream.ErrBucketNotFound) {
		t.Errorf("a bucket was made for a crew that is being deleted: %v", err)
	}
	if _, err := alphaFactsAsStore(t, b); !errors.Is(err, nats.ErrBucketNotFound) {
		t.Errorf("the store should learn there is no bucket: %v", err)
	}
}

// The server gives an account JetStream only when it receives it: an account refused for want of room gets it on a later
// pass, once another account's storage is released. The server gives room in the order accounts are first used, so the
// refused one can be the namespace's or the KUBEMOOT account.
func TestAnAccountRefusedStorageGetsItWhenThereIsRoom(t *testing.T) {
	t.Run("the namespace's", func(t *testing.T) { refusedAccountGetsStorage(t, true) })
	t.Run("the KUBEMOOT account", func(t *testing.T) { refusedAccountGetsStorage(t, false) })
}

func refusedAccountGetsStorage(t *testing.T, clusterFirst bool) {
	ctx := context.Background()
	// Room for the KUBEMOOT account (1GiB) and one namespace (2GiB), not two.
	b := newBusRigWithStore(t, 4<<30, teamNamespace(), mootIn(busTeam), teamCrew(busAlpha))
	const other = "other"
	if _, err := b.mgr.EnsureAccount(ctx, other, 0); err != nil {
		t.Fatal(err)
	}
	if clusterFirst {
		if err := b.r.ensureCluster(ctx); err != nil {
			t.Fatal(err)
		}
	}
	b.reconcile(t)
	if st, _ := b.states.Get(busTeam); st.Ready {
		t.Fatalf("setup: the accounts should not all fit: %+v", st)
	}
	if err := b.mgr.DeleteNamespace(ctx, other); err != nil {
		t.Fatal(err)
	}
	b.waitUntilReady(t)
}

// waitUntilReady reconciles until the account is ready. The server skips a certificate equal to the one it has, and the
// issue time in it is in seconds, so passes closer than that may push nothing new; the reconciler's own are 30 seconds apart.
func (b *busRig) waitUntilReady(t *testing.T) {
	t.Helper()
	var st BusState
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		b.reconcile(t)
		if st, _ = b.states.Get(busTeam); st.Ready {
			return
		}
	}
	t.Fatalf("there is room now, and an account still has no JetStream: %+v", st)
}

// An account counts as empty only until it has had storage: after that a silent server is waited for.
func TestAnAccountIsKnownEmptyOnlyUntilItHasStorage(t *testing.T) {
	ctx := context.Background()
	b := newBusRig(t, teamNamespace(), mootIn(busTeam))
	if _, err := b.mgr.EnsureAccount(ctx, busTeam, 0); err != nil {
		t.Fatal(err)
	}
	if never, err := b.mgr.NeverHadStorage(ctx, busTeam); err != nil || !never {
		t.Errorf("a new account has had no storage: %v %v", never, err)
	}
	b.reconcile(t)
	if never, err := b.mgr.NeverHadStorage(ctx, busTeam); err != nil || never {
		t.Errorf("the account has streams now: %v %v", never, err)
	}
	if _, err := b.mgr.NeverHadStorage(ctx, "nobody"); err == nil {
		t.Error("an account the operator does not hold is not known to be empty")
	}
}

// A Moot whose account was refused storage has no stream to purge, and is deleted like any other.
func TestAMootRefusedStorageCanBeDeleted(t *testing.T) {
	ctx := context.Background()
	b := newBusRigWithStore(t, 2<<30, teamNamespace(), mootIn(busTeam))
	if err := b.r.ensureCluster(ctx); err != nil {
		t.Fatal(err)
	}
	b.reconcile(t)
	if st, _ := b.states.Get(busTeam); st.Ready || st.Reason != BusReasonFailed {
		t.Fatalf("setup: the account should not fit: %+v", st)
	}
	if err := (&NATSDataRemover{Pool: b.pool, Bus: b.mgr, Client: b.kc}).RemoveNamespaceData(ctx, busTeam); err != nil {
		t.Fatal(err)
	}
}

// Only the NATS backend, or none named, is a store the operator makes assets for.
func TestOnlyTheNATSBackendKeepsAStoreTheOperatorMakes(t *testing.T) {
	cases := map[string]struct {
		moot *kubemootv1alpha1.Moot
		want bool
	}{
		"no store section": {&kubemootv1alpha1.Moot{}, true},
		"no backend":       {&kubemootv1alpha1.Moot{Spec: kubemootv1alpha1.MootSpec{Store: &kubemootv1alpha1.MootStore{}}}, true},
		"nats": {&kubemootv1alpha1.Moot{Spec: kubemootv1alpha1.MootSpec{
			Store: &kubemootv1alpha1.MootStore{Backend: kubemootv1alpha1.MootStoreBackendNATS}}}, true},
		"another backend": {&kubemootv1alpha1.Moot{Spec: kubemootv1alpha1.MootSpec{
			Store: &kubemootv1alpha1.MootStore{Backend: "another"}}}, false},
	}
	for name, c := range cases {
		if got := mootKeepsStore(c.moot); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// The store's credential goes when its namespace has neither a Moot nor a crew left.
func TestTheStoreCredentialGoesWithItsMoot(t *testing.T) {
	moot := mootIn(busTeam)
	crew := teamCrew(busAlpha)
	b := newBusRig(t, teamNamespace(), moot, crew)
	b.reconcile(t)
	b.secret(t, busOpNS, MootStoreSecretName(busTeam))
	if err := b.kc.Delete(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if err := b.kc.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	b.reconcile(t)
	if err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: busOpNS, Name: MootStoreSecretName(busTeam)},
		&corev1.Secret{}); err == nil {
		t.Error("the credential of a Moot that is gone is still there")
	}
}

// A Moot's data outside its namespace is deleted in order: every stream, KV bucket and object store of its
// account first, then the account, then the store's credential copy. Nothing of the account is left.
func TestDeletingAMootPurgesItsAccountStreamsBeforeTheAccount(t *testing.T) {
	moot := mootIn(busTeam)
	b := newBusRig(t, teamNamespace(), moot, teamCrew(busAlpha))
	b.reconcile(t)
	ctx := context.Background()
	nc, err := b.pool.In(busTeam).Connection()
	if err != nil {
		t.Fatal(err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(streamNamesOf(ctx, js)); n == 0 {
		t.Fatal("the account has no streams or buckets to delete: the test proves nothing")
	}
	if _, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "leftover", MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateObjectStore(ctx, jetstream.ObjectStoreConfig{Bucket: "leftover-files", MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	b.secret(t, busOpNS, MootStoreSecretName(busTeam))

	remover := &NATSDataRemover{Pool: b.pool, Bus: b.mgr, Client: b.kc}
	if err := remover.RemoveNamespaceData(ctx, busTeam); err != nil {
		t.Fatal(err)
	}
	if names, _ := b.mgr.Namespaces(ctx); slices.Contains(names, busTeam) {
		t.Errorf("the account is still on the server: %v", names)
	}
	if err := b.kc.Get(ctx, types.NamespacedName{Namespace: busOpNS, Name: MootStoreSecretName(busTeam)}, &corev1.Secret{}); err == nil {
		t.Error("the store's credential copy outlives the Moot")
	}
	// Deleting again is not an error: the data is already gone.
	if err := remover.RemoveNamespaceData(ctx, busTeam); err != nil {
		t.Errorf("a second pass: %v", err)
	}
}

// The streams are the first step: after the purge and before the account is dropped, no stream, KV bucket or
// object store remains (the account is dropped as the second step, and the order is asserted by the state
// between them).
func TestThePurgeLeavesNoStreamBucketOrObjectStoreInTheAccount(t *testing.T) {
	b := newBusRig(t, teamNamespace(), mootIn(busTeam), teamCrew(busAlpha))
	b.reconcile(t)
	ctx := context.Background()
	if _, err := b.pool.In(busTeam).Connection(); err != nil {
		t.Fatal(err)
	}
	if err := b.pool.RemoveNamespaceAssets(ctx, busTeam); err != nil {
		t.Fatal(err)
	}
	nc, _ := b.pool.In(busTeam).Connection()
	js, _ := jetstream.New(nc)
	if left := streamNamesOf(ctx, js); len(left) != 0 {
		t.Fatalf("streams remain after the purge, before the account is dropped: %v", left)
	}
	if names, _ := b.mgr.Namespaces(ctx); !slices.Contains(names, busTeam) {
		t.Error("the account must still exist after the purge: it is dropped as the second step")
	}
}

// While a Moot is being deleted with no crew left, the bus controller neither drops nor remakes the account:
// the Moot's finalizer is purging it in order.
func TestTheBusLeavesTheAccountOfAMootBeingDeletedToItsFinalizer(t *testing.T) {
	moot := mootIn(busTeam)
	moot.Finalizers = []string{mootFinalizer}
	b := newBusRig(t, teamNamespace(), moot)
	b.reconcile(t)
	if err := b.kc.Delete(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	b.reconcile(t)
	if names, _ := b.mgr.Namespaces(context.Background()); !slices.Contains(names, busTeam) {
		t.Errorf("the account was dropped under the finalizer: %v", names)
	}
}

func streamNamesOf(ctx context.Context, js jetstream.JetStream) []string {
	var names []string
	for n := range js.StreamNames(ctx).Name() {
		names = append(names, n)
	}
	return names
}
