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
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	storeTestNS           = "team-a"
	storeTestImage        = "registry.example/moot-store:1.2.3"
	pilotAgents           = "pilot-agents"
	ownAccount            = "mine"
	storeImageEnv         = "img:1"
	storeOtherBackend     = "another"
	agentRuntimeComponent = "agent-runtime"
)

func storeScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := kubemootv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func storeMoot() *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: storeTestNS, UID: "m1"}}
}

func storeCrew(name string) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: storeTestNS}}
}

func storeAgent(name, crew, serviceAccount string) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: storeTestNS, Labels: map[string]string{labelCrew: crew}}}
	if serviceAccount != "" {
		a.Spec.Deployment = &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: serviceAccount}
	}
	return a
}

// storeRig is a Moot reconciler with a store configured, on a fake API server that already holds the
// NATS credential the bus reconciler mints for the Moot's store.
type storeRig struct {
	r *MootReconciler
	c client.Client
}

func newStoreRig(t *testing.T, withCreds bool, objs ...client.Object) *storeRig {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	if withCreds {
		objs = append(objs, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: MootStoreSecretName(storeTestNS), Namespace: defaultOperatorNamespace},
			Data:       map[string][]byte{"nats.creds": []byte("creds")},
		})
	}
	s := storeScheme(t)
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).WithStatusSubresource(&kubemootv1alpha1.Moot{}).Build()
	r := &MootReconciler{Client: c, Scheme: s, ConfigCache: NewConfigCache(), Store: &MootStoreConfig{
		Image: storeTestImage, Replicas: 1, OperatorServiceAccount: defaultOperatorSA,
		Settings: map[string]string{"MOOT_STORE_FACT_TTL": "100h", "MOOT_STORE_PEOPLE": valueTrue},
	}}
	return &storeRig{r: r, c: c}
}

func (g *storeRig) reconcile(t *testing.T, moot *kubemootv1alpha1.Moot) {
	t.Helper()
	if err := g.r.reconcileStore(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
}

func (g *storeRig) key(name string) types.NamespacedName {
	return types.NamespacedName{Namespace: storeTestNS, Name: name}
}

func (g *storeRig) callers(t *testing.T) []storeCaller {
	t.Helper()
	cm := &corev1.ConfigMap{}
	if err := g.c.Get(context.Background(), g.key(storeCallersMap), cm); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Callers []storeCaller `json:"callers"`
	}
	if err := json.Unmarshal([]byte(cm.Data[storeCallersFile]), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Callers
}

func storeCondition(m *kubemootv1alpha1.Moot) *metav1.Condition {
	return meta.FindStatusCondition(m.Status.Conditions, kubemootv1alpha1.MootConditionStore)
}

func TestTheMootStoreIsMadeInTheMootsNamespaceFromTheInstallsSettings(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot, storeCrew("pilot"))
	g.reconcile(t, moot)

	dep := &appsv1.Deployment{}
	if err := g.c.Get(context.Background(), g.key(MootStoreName), dep); err != nil {
		t.Fatalf("no Deployment: %v", err)
	}
	if !metav1.IsControlledBy(dep, moot) {
		t.Error("the store goes with the Moot")
	}
	pod := dep.Spec.Template.Spec
	c := pod.Containers[0]
	if c.Image != storeTestImage || pod.ServiceAccountName != MootStoreName {
		t.Errorf("image %q, service account %q", c.Image, pod.ServiceAccountName)
	}
	checkStoreEnv(t, c)
	if sc := c.SecurityContext; sc == nil || !*sc.ReadOnlyRootFilesystem || *sc.AllowPrivilegeEscalation {
		t.Errorf("security context %+v", sc)
	}
	checkStoreReadsItsKeys(t, pod.SecurityContext)
}

// checkStoreReadsItsKeys: the key Secrets mount 0440, so without the pod's group on them the
// non-root store cannot read its hash key.
func checkStoreReadsItsKeys(t *testing.T, psc *corev1.PodSecurityContext) {
	t.Helper()
	if psc == nil || psc.FSGroup == nil || psc.RunAsGroup == nil || *psc.FSGroup != *psc.RunAsGroup {
		t.Errorf("the store's group must own its mounted keys: pod security context %+v", psc)
	}
}

func TestTheMootStoreHasAServiceAtTheAddressTheClientsUse(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot)
	g.reconcile(t, moot)
	svc := &corev1.Service{}
	if err := g.c.Get(context.Background(), g.key(MootStoreName), svc); err != nil || svc.Spec.Ports[0].Port != MootStorePort {
		t.Fatalf("Service: %v %+v", err, svc.Spec.Ports)
	}
	if got := MootStoreURL(storeTestNS); got != "http://moot-store.team-a.svc:8080" {
		t.Errorf("the address the clients use does not match the Service: %s", got)
	}
}

func checkStoreEnv(t *testing.T, c corev1.Container) {
	t.Helper()
	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	if env["MOOT_STORE_NAMESPACE"] != storeTestNS || env["MOOT_STORE_FACT_TTL"] != "100h" || env["MOOT_STORE_BACKEND"] != "nats" {
		t.Errorf("env = %v", env)
	}
	if env["MOOT_STORE_PEOPLE"] != valueFalse {
		t.Errorf("a Moot keeps nothing about people unless it says so, and an install-wide setting cannot turn it on: %v", env["MOOT_STORE_PEOPLE"])
	}
	if env["NATS_CREDS_FILE"] == "" {
		t.Errorf("the store has no NATS credential: %v", env)
	}
}

func TestTheStoreServiceAccountMayOnlyCreateTokenReviews(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot)
	g.reconcile(t, moot)
	cr := &rbacv1.ClusterRole{}
	if err := g.c.Get(context.Background(), types.NamespacedName{Name: storeRBACName(storeTestNS)}, cr); err != nil {
		t.Fatal(err)
	}
	if len(cr.Rules) != 1 || cr.Rules[0].Resources[0] != tokenReviewsResource || cr.Rules[0].Verbs[0] != "create" {
		t.Errorf("rules = %+v", cr.Rules)
	}
	crb := &rbacv1.ClusterRoleBinding{}
	if err := g.c.Get(context.Background(), types.NamespacedName{Name: storeRBACName(storeTestNS)}, crb); err != nil {
		t.Fatal(err)
	}
	if len(crb.Subjects) != 1 || crb.Subjects[0].Name != MootStoreName || crb.Subjects[0].Namespace != storeTestNS {
		t.Errorf("subjects = %+v", crb.Subjects)
	}
}

func TestTheCallersAreTheMootsDoorTheOperatorAndEachCrewsAgents(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot, storeCrew("pilot"), storeCrew("scribe"), storeAgent("a1", "scribe", "scribe-sa"))
	g.reconcile(t, moot)
	want := map[storeCaller]bool{
		{Namespace: storeTestNS, ServiceAccount: "moot-door", Component: "gateway"}:                                 true,
		{Namespace: defaultOperatorNamespace, ServiceAccount: defaultOperatorSA, Component: componentOperator}:      true,
		{Namespace: storeTestNS, ServiceAccount: pilotAgents, Component: agentRuntimeComponent, Crew: "pilot"}:      true,
		{Namespace: storeTestNS, ServiceAccount: "scribe-agents", Component: agentRuntimeComponent, Crew: "scribe"}: true,
		{Namespace: storeTestNS, ServiceAccount: "scribe-sa", Component: agentRuntimeComponent, Crew: "scribe"}:     true,
	}
	got := g.callers(t)
	if len(got) != len(want) {
		t.Fatalf("callers = %+v", got)
	}
	for _, c := range got {
		if !want[c] {
			t.Errorf("unexpected caller %+v", c)
		}
	}
}

func TestTheCallersChangeAsCrewsComeAndGo(t *testing.T) {
	moot := storeMoot()
	pilot := storeCrew("pilot")
	g := newStoreRig(t, true, moot, pilot)
	g.reconcile(t, moot)
	if n := len(g.callers(t)); n != 3 {
		t.Fatalf("callers = %d, want the door, the operator and one crew", n)
	}
	dep := &appsv1.Deployment{}
	_ = g.c.Get(context.Background(), g.key(MootStoreName), dep)
	before := dep.Spec.Template.Annotations["kubemoot.ai/callers-checksum"]

	if err := g.c.Create(context.Background(), storeCrew("scribe")); err != nil {
		t.Fatal(err)
	}
	g.reconcile(t, moot)
	if n := len(g.callers(t)); n != 4 {
		t.Fatalf("a new crew is a new caller: %d", n)
	}
	_ = g.c.Get(context.Background(), g.key(MootStoreName), dep)
	if dep.Spec.Template.Annotations["kubemoot.ai/callers-checksum"] == before {
		t.Error("the store pods are not restarted to read the new callers")
	}

	if err := g.c.Delete(context.Background(), pilot); err != nil {
		t.Fatal(err)
	}
	g.reconcile(t, moot)
	for _, c := range g.callers(t) {
		if c.Crew == "pilot" {
			t.Errorf("a retired crew is still a caller: %+v", c)
		}
	}
}

func TestAServiceAccountTwoCrewsNameIsTheFirstCrewsAndTheMootSaysSo(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot, storeCrew(rjAlpha), storeCrew("beta"),
		storeAgent("a1", rjAlpha, "shared"), storeAgent("b1", "beta", "shared"))
	g.reconcile(t, moot)
	owners := 0
	for _, c := range g.callers(t) {
		if c.ServiceAccount == "shared" {
			owners++
			if c.Crew != rjAlpha {
				t.Errorf("shared belongs to %s, want the first crew by name", c.Crew)
			}
		}
	}
	if owners != 1 {
		t.Errorf("shared is listed %d times; the store refuses a list that names a ServiceAccount twice", owners)
	}
	got := &kubemootv1alpha1.Moot{}
	if err := g.c.Get(context.Background(), client.ObjectKeyFromObject(moot), got); err != nil {
		t.Fatal(err)
	}
	if cond := storeCondition(moot); cond == nil || cond.Reason != reasonStoreSharedSA || !strings.Contains(cond.Message, "shared") {
		t.Errorf("condition = %+v", cond)
	}
}

func TestTheHashKeyIsMadeOnceAndNeverRotated(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot)
	g.reconcile(t, moot)
	secret := &corev1.Secret{}
	if err := g.c.Get(context.Background(), g.key(storeHashKeySecret), secret); err != nil {
		t.Fatal(err)
	}
	first := string(secret.Data[storeHashKeyKey])
	if len(first) < 32 {
		t.Fatalf("the key is %d bytes", len(first))
	}
	if len(secret.OwnerReferences) != 0 {
		t.Error("the hash key has an owner, so deleting the Moot would delete the key that links people to what they produced")
	}
	g.reconcile(t, moot)
	if err := g.c.Get(context.Background(), g.key(storeHashKeySecret), secret); err != nil || string(secret.Data[storeHashKeyKey]) != first {
		t.Fatalf("the operator rotated the hash key: %v", err)
	}
}

func TestAMootThatTurnsPeopleOnTellsItsStore(t *testing.T) {
	moot := storeMoot()
	moot.Spec.Memory = &kubemootv1alpha1.MootMemory{PersonScope: &kubemootv1alpha1.PersonMemoryScope{Enabled: true}}
	g := newStoreRig(t, true, moot)
	g.r.Store.Settings = nil
	g.reconcile(t, moot)
	dep := &appsv1.Deployment{}
	if err := g.c.Get(context.Background(), g.key(MootStoreName), dep); err != nil {
		t.Fatal(err)
	}
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "MOOT_STORE_PEOPLE" && e.Value != valueTrue {
			t.Errorf("MOOT_STORE_PEOPLE = %s", e.Value)
		}
	}
}

func TestTheStoreConditionFollowsTheDeploymentsReadiness(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot)
	g.reconcile(t, moot)
	if cond := storeCondition(moot); cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonStoreStarting {
		t.Fatalf("no ready replica: %+v", cond)
	}
	dep := &appsv1.Deployment{}
	if err := g.c.Get(context.Background(), g.key(MootStoreName), dep); err != nil {
		t.Fatal(err)
	}
	dep.Status.ReadyReplicas = 1
	if err := g.c.Status().Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	g.reconcile(t, moot)
	if cond := storeCondition(moot); cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != reasonStoreReady {
		t.Errorf("a ready replica: %+v", cond)
	}
}

func TestTheStoreWaitsForItsNATSCredentialAndOnlyThen(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, false, moot)
	g.reconcile(t, moot)
	if cond := storeCondition(moot); cond == nil || cond.Reason != reasonStoreWaitingOnBus || cond.Status != metav1.ConditionFalse {
		t.Errorf("condition = %+v", cond)
	}
	err := g.c.Get(context.Background(), g.key(MootStoreName), &appsv1.Deployment{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("a store was made with no credential: %v", err)
	}
}

func TestTheNATSCredentialIsCopiedIntoTheMootsNamespace(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot)
	g.reconcile(t, moot)
	secret := &corev1.Secret{}
	if err := g.c.Get(context.Background(), g.key(MootStoreSecretName(storeTestNS)), secret); err != nil {
		t.Fatalf("the Deployment mounts a Secret that is not in its namespace: %v", err)
	}
}

func TestAnotherBackendIsNotDeployedByTheOperator(t *testing.T) {
	moot := storeMoot()
	moot.Spec.Store = &kubemootv1alpha1.MootStore{Backend: storeOtherBackend}
	g := newStoreRig(t, true, moot)
	g.reconcile(t, moot)
	if cond := storeCondition(moot); cond == nil || cond.Reason != reasonStoreBackend {
		t.Errorf("condition = %+v", cond)
	}
}

func TestRemovingAMootsStoreKeepsItsHashKeyUnlessTheMootDoesNotRetain(t *testing.T) {
	for retain, wantKey := range map[bool]bool{true: true, false: false} {
		moot := storeMoot()
		moot.Spec.Store = &kubemootv1alpha1.MootStore{RetainOnDelete: &retain}
		g := newStoreRig(t, true, moot)
		g.reconcile(t, moot)
		if err := g.r.removeStore(context.Background(), moot); err != nil {
			t.Fatal(err)
		}
		err := g.c.Get(context.Background(), g.key(storeHashKeySecret), &corev1.Secret{})
		if kept := err == nil; kept != wantKey {
			t.Errorf("retainOnDelete=%v: key kept=%v, want %v", retain, kept, wantKey)
		}
		if err := g.c.Get(context.Background(), types.NamespacedName{Name: storeRBACName(storeTestNS)}, &rbacv1.ClusterRole{}); !apierrors.IsNotFound(err) {
			t.Errorf("the store's cluster RBAC outlives the store: %v", err)
		}
	}
}

func TestTheStoreSettingsAreReadFromTheEnvironment(t *testing.T) {
	env := map[string]string{
		envStoreImage: storeImageEnv, envStoreReplicas: "2", envOperatorServiceAccount: "op-sa",
		envStoreResources:    `{"limits":{"memory":"256Mi"}}`,
		envStoreNodeSelector: `{"disk":"ssd"}`,
		envStoreTolerations:  `[{"key":"k","operator":"Exists"}]`,
		envStoreSettings:     `{"MOOT_STORE_FACT_TTL":"10h"}`,
	}
	cfg, err := MootStoreConfigFromEnv(func(k string) string { return env[k] })
	if err != nil || cfg == nil {
		t.Fatalf("%v %v", cfg, err)
	}
	if cfg.Image != storeImageEnv || cfg.Replicas != 2 || cfg.OperatorServiceAccount != "op-sa" {
		t.Errorf("cfg = %+v", cfg)
	}
	if cfg.NodeSelector["disk"] != "ssd" || len(cfg.Tolerations) != 1 {
		t.Errorf("placement = %+v %+v", cfg.NodeSelector, cfg.Tolerations)
	}
	if cfg.Settings["MOOT_STORE_FACT_TTL"] != "10h" || cfg.Resources.Limits.Memory().String() != "256Mi" {
		t.Errorf("settings = %+v %+v", cfg.Settings, cfg.Resources)
	}
}

func TestNoStoreImageRunsNoStore(t *testing.T) {
	if none, err := MootStoreConfigFromEnv(func(string) string { return "" }); none != nil || err != nil {
		t.Errorf("no image runs no store: %v %v", none, err)
	}
}

func TestABadStoreSettingStopsTheOperatorAtStart(t *testing.T) {
	for _, bad := range []map[string]string{
		{envStoreImage: storeImageEnv, envStoreReplicas: "0"}, {envStoreImage: storeImageEnv, envStoreReplicas: "x"},
		{envStoreImage: storeImageEnv, envStoreResources: "{"}, {envStoreImage: storeImageEnv, envStoreSettings: "[]"},
	} {
		if _, err := MootStoreConfigFromEnv(func(k string) string { return bad[k] }); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// The default Moot: made for a namespace that has a crew and no Moot, with secure defaults, and never
// changing a Moot that is there.
func TestACrewInANamespaceWithNoMootGetsTheDefaultMoot(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(storeScheme(t)).Build()
	moot, err := ensureMoot(context.Background(), c, storeTestNS)
	if err != nil || moot == nil {
		t.Fatalf("%v %v", moot, err)
	}
	got := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: storeTestNS, Name: kubemootv1alpha1.MootName}, got); err != nil {
		t.Fatal(err)
	}
	if got.Labels[labelMadeBy] != madeByOperatorValue {
		t.Errorf("labels = %v: nothing says the operator made it", got.Labels)
	}
	access := got.Spec.Door.Access
	if access.AllowAnonymous == nil || *access.AllowAnonymous || access.TokenReview == nil || !*access.TokenReview {
		t.Errorf("access = %+v, want identity required and no anonymous callers", access)
	}
	if mootKeepsPeople(got) {
		t.Error("the default Moot keeps data about people")
	}
}

func TestADeclaredMootIsNeverOverwrittenByTheDefault(t *testing.T) {
	declared := storeMoot()
	yes := true
	declared.Spec.Door = &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{AllowAnonymous: &yes}}
	declared.Spec.Memory = &kubemootv1alpha1.MootMemory{PersonScope: &kubemootv1alpha1.PersonMemoryScope{Enabled: true}}
	c := fake.NewClientBuilder().WithScheme(storeScheme(t)).WithObjects(declared).Build()
	for i := 0; i < 2; i++ {
		if _, err := ensureMoot(context.Background(), c, storeTestNS); err != nil {
			t.Fatal(err)
		}
	}
	got := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(declared), got); err != nil {
		t.Fatal(err)
	}
	if !*got.Spec.Door.Access.AllowAnonymous || !mootKeepsPeople(got) || got.Labels[labelMadeBy] != "" {
		t.Errorf("the declared Moot was changed: %+v labels %v", got.Spec, got.Labels)
	}
}

func TestAMootBeingDeletedIsStillTheMootOfItsNamespace(t *testing.T) {
	moot := storeMoot()
	now := metav1.Now()
	moot.DeletionTimestamp = &now
	moot.Finalizers = []string{mootFinalizer}
	c := fake.NewClientBuilder().WithScheme(storeScheme(t)).WithObjects(moot).Build()
	got, err := ensureMoot(context.Background(), c, storeTestNS)
	if err != nil || got == nil || got.DeletionTimestamp == nil {
		t.Fatalf("%v %v: a second Moot would be made, or the crew would lose its door", got, err)
	}
}

func TestAFailedReadOfTheMootIsNotTakenForNoMoot(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build() // no Moot kind: every read fails
	if moot, err := ensureMoot(context.Background(), c, storeTestNS); err == nil {
		t.Fatalf("a failed read made a Moot: %v", moot)
	}
}

func TestTheCrewsAgentsRunAsTheCrewsOwnServiceAccountWithNoAPIToken(t *testing.T) {
	scheme := storeScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	crew := storeCrew("pilot")
	crew.UID = "c1"
	r := &CrewReconciler{Client: c, Scheme: scheme}
	for i := 0; i < 2; i++ {
		if err := r.ensureAgentServiceAccount(context.Background(), crew); err != nil {
			t.Fatal(err)
		}
	}
	sa := &corev1.ServiceAccount{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: storeTestNS, Name: pilotAgents}, sa); err != nil {
		t.Fatal(err)
	}
	if sa.AutomountServiceAccountToken == nil || *sa.AutomountServiceAccountToken {
		t.Error("the agents' ServiceAccount mounts an API token")
	}
	if !metav1.IsControlledBy(sa, crew) {
		t.Error("the ServiceAccount does not go with its crew")
	}
}

func TestAnAgentRunsAsItsCrewsAccountUnlessItNamesItsOwn(t *testing.T) {
	ar := &AgentReconciler{}
	a := storeAgent("a1", "pilot", "")
	if _, _, _, got := ar.resolveDeploymentParams(a); got != pilotAgents {
		t.Errorf("service account = %q", got)
	}
	if automount := automountTokenForAgent(a, pilotAgents); automount == nil || *automount {
		t.Error("an agent pod on the crew's account gets an API token")
	}
	own := storeAgent("a2", "pilot", ownAccount)
	if _, _, _, got := ar.resolveDeploymentParams(own); got != ownAccount {
		t.Errorf("an agent's own ServiceAccount was replaced: %q", got)
	}
	if automount := automountTokenForAgent(own, ownAccount); automount != nil {
		t.Error("an agent that names its own account loses its token")
	}
	alone := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a3", Namespace: storeTestNS}}
	if _, _, _, got := ar.resolveDeploymentParams(alone); got != "" {
		t.Errorf("an agent in no crew runs as %q, want the namespace default", got)
	}
}

// An Agent author can name any ServiceAccount, so a claim on another crew's account, or on the door's,
// must give them neither: another crew's memory is not theirs to read or write, and a duplicate entry
// would stop the store from loading its callers.
func TestAnAgentCannotClaimAnotherCrewsAccountOrTheDoors(t *testing.T) {
	moot := storeMoot()
	g := newStoreRig(t, true, moot, storeCrew("a"), storeCrew("b"),
		storeAgent("a1", "a", "b-agents"), storeAgent("a2", "a", storeDoorServiceAccount), storeAgent("b1", "b", ""))
	g.reconcile(t, moot)
	seen := map[string]int{}
	for _, c := range g.callers(t) {
		seen[c.ServiceAccount]++
		checkNoStolenAccount(t, c)
	}
	for sa, n := range seen {
		if n > 1 {
			t.Errorf("%s is listed %d times; the store refuses such a list", sa, n)
		}
	}
	if seen["b-agents"] != 1 || seen["a-agents"] != 1 {
		t.Errorf("each crew keeps its own account: %v", seen)
	}
	if cond := storeCondition(moot); cond == nil || cond.Reason != reasonStoreSharedSA {
		t.Errorf("the Moot does not say a claim was refused: %+v", cond)
	}
}

func checkNoStolenAccount(t *testing.T, c storeCaller) {
	t.Helper()
	if c.ServiceAccount == "b-agents" && c.Crew != "b" {
		t.Errorf("crew %s was given crew b's account", c.Crew)
	}
	if c.ServiceAccount == storeDoorServiceAccount && c.Component != "gateway" {
		t.Errorf("the door's account was given to %+v", c)
	}
}
