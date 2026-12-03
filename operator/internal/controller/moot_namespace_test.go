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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func TestResolveMootNamespaceReplacesTheOneStar(t *testing.T) {
	cases := []struct {
		pattern, name, want string
		wantErr             bool
	}{
		{"*", selCrew, selCrew, false},
		{mootTestPattern, selCrew, mootTestPilotNS, false},
		{"jon-*-moot", selCrew, "jon-pilot-moot", false},
		{"no-star", selCrew, "", true},
		{"two-*-*", selCrew, "", true},
		{"*", "Has.Dots", "", true},
		{"*", "", "", true},
		{mootTestPattern, strings.Repeat("a", 60), "", true},
		{"*", strings.Repeat("a", 63), strings.Repeat("a", 63), false},
	}
	for _, tc := range cases {
		got, err := resolveMootNamespace(tc.pattern, tc.name)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("resolve(%q, %q) = %q, %v; want %q, error %v", tc.pattern, tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestOnlyBothLabelsNamingTheMootGiveItTheNamespace(t *testing.T) {
	both := func(managedBy, moot string) *corev1.Namespace {
		return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
			labelManagedBy: managedBy, kubemootv1alpha1.MootNamespaceLabel: moot}}}
	}
	cases := map[string]struct {
		ns   *corev1.Namespace
		want bool
	}{
		"both name the Moot":  {both(mootNamespaceManagedBy, selCrew), true},
		"another Moot":        {both(mootNamespaceManagedBy, mootTestRival), false},
		"another manager":     {both("not-kubemoot", selCrew), false},
		"the operator's own":  {both("kubemoot-operator", selCrew), false},
		"no labels":           {&corev1.Namespace{}, false},
		"only the moot label": {&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{kubemootv1alpha1.MootNamespaceLabel: selCrew}}}, false},
	}
	for name, tc := range cases {
		if got := ownsNamespaceLabels(tc.ns, selCrew); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// deletion rig: a Moot with the finalizer, owning namespace mootTestTeamKey, being deleted.
type deletionRig struct {
	c   client.Client
	r   *MootReconciler
	rec *events.FakeRecorder
	key types.NamespacedName
}

func newDeletionRig(t *testing.T, ns *corev1.Namespace, origin kubemootv1alpha1.MootNamespaceOrigin, objs ...client.Object) *deletionRig {
	t.Helper()
	moot := fakeMoot()
	moot.Finalizers = []string{mootFinalizer}
	moot.Status.NamespaceOrigin = origin
	all := append([]client.Object{moot, ns}, objs...)
	c := mootFakeClient(t, all...)
	if err := c.Delete(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFakeRecorder(10)
	return &deletionRig{c: c, rec: rec, r: &MootReconciler{Client: c, Recorder: rec}, key: client.ObjectKeyFromObject(moot)}
}

func (d *deletionRig) reconcile(t *testing.T) {
	t.Helper()
	if _, err := d.r.Reconcile(context.Background(), reconcile.Request{NamespacedName: d.key}); err != nil {
		t.Fatal(err)
	}
}

func (d *deletionRig) namespaceExists(t *testing.T) bool {
	t.Helper()
	err := d.c.Get(context.Background(), types.NamespacedName{Name: mootTestNamespace}, &corev1.Namespace{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func (d *deletionRig) mootExists(t *testing.T) bool {
	t.Helper()
	err := d.c.Get(context.Background(), d.key, &kubemootv1alpha1.Moot{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func ownedNamespace(name string) *corev1.Namespace {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	markMootNamespace(ns, mootTestNamespace)
	return ns
}

func TestDeletingAMootDeletesItsCrewsBeforeItsNamespace(t *testing.T) {
	crew := mootCrew("member-one")
	crew.Finalizers = []string{"retire.example/finalizer"} // a retiring crew still needs the Moot
	d := newDeletionRig(t, ownedNamespace(mootTestNamespace), kubemootv1alpha1.MootNamespaceCreated, crew)

	d.reconcile(t)
	got := &kubemootv1alpha1.Crew{}
	if err := d.c.Get(context.Background(), client.ObjectKeyFromObject(crew), got); err != nil || got.DeletionTimestamp.IsZero() {
		t.Fatalf("the crew should be deleting: %v %v", got.DeletionTimestamp, err)
	}
	if !d.namespaceExists(t) || !d.mootExists(t) {
		t.Fatal("the namespace and the Moot stay while a crew retires")
	}
	held := &kubemootv1alpha1.Moot{}
	_ = d.c.Get(context.Background(), d.key, held)
	if cond := meta.FindStatusCondition(held.Status.Conditions, kubemootv1alpha1.MootConditionReady); cond == nil || cond.Reason != reasonDeletingCrews {
		t.Errorf("Ready = %+v, want reason %s", cond, reasonDeletingCrews)
	}

	got.Finalizers = nil
	if err := d.c.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	d.reconcile(t)
	if d.namespaceExists(t) {
		t.Error("the namespace goes after the crews")
	}
	if d.mootExists(t) {
		t.Error("the Moot goes after its namespace")
	}
}

func TestDeletingAMootKeepsANamespaceItDoesNotOwn(t *testing.T) {
	other := ownedNamespace(mootTestNamespace)
	other.Labels[kubemootv1alpha1.MootNamespaceLabel] = mootTestElse
	noLabels := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: mootTestNamespace}}
	otherManager := ownedNamespace(mootTestNamespace)
	otherManager.Labels[labelManagedBy] = "not-kubemoot"
	cases := map[string]struct {
		ns     *corev1.Namespace
		origin kubemootv1alpha1.MootNamespaceOrigin
	}{
		"another Moot's label":     {other, kubemootv1alpha1.MootNamespaceAdopted},
		"no labels":                {noLabels, kubemootv1alpha1.MootNamespaceAdopted},
		"another manager":          {otherManager, kubemootv1alpha1.MootNamespaceCreated},
		"labelled but no origin":   {ownedNamespace(mootTestNamespace), ""},
		"labelled, a system space": {ownedNamespace(testKubeSystemNS), kubemootv1alpha1.MootNamespaceAdopted},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := newDeletionRig(t, tc.ns, tc.origin)
			if tc.ns.Name == testKubeSystemNS {
				moot := &kubemootv1alpha1.Moot{}
				_ = d.c.Get(context.Background(), d.key, moot)
				moot.Status.Namespace = testKubeSystemNS
				if err := d.c.Status().Update(context.Background(), moot); err != nil {
					t.Fatal(err)
				}
			}
			d.reconcile(t)
			if d.mootExists(t) {
				t.Error("the Moot is deleted either way")
			}
			err := d.c.Get(context.Background(), types.NamespacedName{Name: tc.ns.Name}, &corev1.Namespace{})
			if err != nil {
				t.Errorf("the namespace must be kept: %v", err)
			}
		})
	}
}

func TestDeletingAMootRecordsOneContentFreeEvent(t *testing.T) {
	d := newDeletionRig(t, ownedNamespace(mootTestNamespace), kubemootv1alpha1.MootNamespaceCreated)
	d.reconcile(t)
	select {
	case e := <-d.rec.Events:
		if !strings.Contains(e, "Moot "+mootTestNamespace+" deleted") || !strings.Contains(e, "unknown") {
			t.Errorf("event = %q", e)
		}
	default:
		t.Fatal("no event was recorded")
	}
}

func TestDeletingAMootNamesTheUserTheClientStamped(t *testing.T) {
	moot := fakeMoot()
	moot.Finalizers = []string{mootFinalizer}
	moot.Annotations = map[string]string{annoDeletedBy: "alice"}
	c := mootFakeClient(t, moot, ownedNamespace(mootTestNamespace))
	rec := events.NewFakeRecorder(5)
	r := &MootReconciler{Client: c, Recorder: rec}
	_ = c.Delete(context.Background(), moot)
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(moot)}); err != nil {
		t.Fatal(err)
	}
	if e := <-rec.Events; !strings.Contains(e, "by alice") {
		t.Errorf("event = %q", e)
	}
}

type recordingRemover struct {
	calls []string
	err   error
}

func (r *recordingRemover) RemoveNamespaceData(_ context.Context, ns string) error {
	r.calls = append(r.calls, ns)
	return r.err
}

func TestTheMootsDataIsDeletedBeforeItsNamespaceAndAFailureKeepsTheMoot(t *testing.T) {
	d := newDeletionRig(t, ownedNamespace(mootTestNamespace), kubemootv1alpha1.MootNamespaceCreated)
	rm := &recordingRemover{err: context.DeadlineExceeded}
	d.r.Data = rm
	if _, err := d.r.Reconcile(context.Background(), reconcile.Request{NamespacedName: d.key}); err == nil {
		t.Fatal("a failed data deletion is returned, to be retried")
	}
	if !d.namespaceExists(t) || !d.mootExists(t) {
		t.Fatal("neither the namespace nor the Moot goes while the data remains")
	}
	rm.err = nil
	d.reconcile(t)
	if len(rm.calls) != 2 || rm.calls[1] != mootTestNamespace || d.namespaceExists(t) || d.mootExists(t) {
		t.Errorf("calls %v, namespace %v, moot %v", rm.calls, d.namespaceExists(t), d.mootExists(t))
	}
}

// Creating, refusing and adopting the namespace.

func reconcileNew(t *testing.T, moot *kubemootv1alpha1.Moot, objs ...client.Object) (*kubemootv1alpha1.Moot, client.Client) {
	t.Helper()
	c := mootFakeClient(t, append([]client.Object{moot}, objs...)...)
	r := &MootReconciler{Client: c}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(moot)}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(moot), got); err != nil {
		t.Fatal(err)
	}
	return got, c
}

func newMootNamed(name, pattern string) *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: name, Generation: 1},
		Spec: kubemootv1alpha1.MootSpec{NamespacePattern: pattern}}
}

func availability(m *kubemootv1alpha1.Moot) *metav1.Condition {
	return meta.FindStatusCondition(m.Status.Conditions, kubemootv1alpha1.MootConditionNamespaceAvailable)
}

func TestAMootCreatesItsNamespaceFromThePatternWithBothLabels(t *testing.T) {
	got, c := reconcileNew(t, newMootNamed(selCrew, mootTestPattern))
	if got.Status.Namespace != mootTestPilotNS || got.Status.NamespaceOrigin != kubemootv1alpha1.MootNamespaceCreated {
		t.Fatalf("status = %+v", got.Status)
	}
	ns := &corev1.Namespace{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: mootTestPilotNS}, ns); err != nil {
		t.Fatal(err)
	}
	if !ownsNamespaceLabels(ns, selCrew) {
		t.Errorf("labels = %v", ns.Labels)
	}
	if cond := availability(got); cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != reasonNamespaceCreated {
		t.Errorf("NamespaceAvailable = %+v", cond)
	}
}

func TestAMootWithNoPatternUsesTheInstallDefault(t *testing.T) {
	got, _ := reconcileNew(t, newMootNamed(selCrew, ""))
	if got.Status.Namespace != selCrew {
		t.Errorf("namespace = %q, want the Moot's name", got.Status.Namespace)
	}
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
		Moot: &kubemootv1alpha1.MootConfig{NamespacePattern: "team-*"}}})
	m := newMootNamed(selCrew, "")
	c := mootFakeClient(t, m)
	r := &MootReconciler{Client: c, ConfigCache: cache}
	if _, err := r.reconcileNamespace(context.Background(), m); err != nil || m.Status.Namespace != "team-pilot" {
		t.Errorf("namespace = %q, %v", m.Status.Namespace, err)
	}
}

func TestTheResolvedNamespaceIsNeverRecomputed(t *testing.T) {
	m := newMootNamed(selCrew, "")
	m.Status.Namespace = "was-resolved"
	got, _ := reconcileNew(t, m)
	if got.Status.Namespace != "was-resolved" {
		t.Errorf("namespace = %q", got.Status.Namespace)
	}
}

func TestAMootRefusesAnExistingNamespaceItDidNotCreate(t *testing.T) {
	existing := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: selCrew}}
	got, c := reconcileNew(t, newMootNamed(selCrew, "*"), existing)
	if got.Status.Namespace != "" {
		t.Errorf("status.namespace = %q: nothing is taken", got.Status.Namespace)
	}
	if cond := availability(got); cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonNamespaceExists {
		t.Errorf("NamespaceAvailable = %+v", cond)
	}
	ns := &corev1.Namespace{}
	_ = c.Get(context.Background(), types.NamespacedName{Name: selCrew}, ns)
	if ns.Labels[kubemootv1alpha1.MootNamespaceLabel] != "" {
		t.Errorf("the namespace was labelled: %v", ns.Labels)
	}
}

func TestAMootAdoptsAnExistingNamespaceWhenAskedAndLabelsIt(t *testing.T) {
	m := newMootNamed(selCrew, "*")
	m.Spec.AdoptNamespace = true
	existing := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: selCrew, Labels: map[string]string{mootTestTeamKey: "x"}}}
	got, c := reconcileNew(t, m, existing)
	if got.Status.Namespace != selCrew || got.Status.NamespaceOrigin != kubemootv1alpha1.MootNamespaceAdopted {
		t.Fatalf("status = %+v", got.Status)
	}
	ns := &corev1.Namespace{}
	_ = c.Get(context.Background(), types.NamespacedName{Name: selCrew}, ns)
	if !ownsNamespaceLabels(ns, selCrew) || ns.Labels[mootTestTeamKey] != "x" {
		t.Errorf("labels = %v", ns.Labels)
	}
}

func TestAMootNeverTakesANamespaceAnotherMootOwns(t *testing.T) {
	m := newMootNamed(selCrew, "*")
	m.Spec.AdoptNamespace = true
	owned := ownedNamespace(selCrew)
	owned.Labels[kubemootv1alpha1.MootNamespaceLabel] = "owner-moot"
	got, _ := reconcileNew(t, m, owned)
	if cond := availability(got); got.Status.Namespace != "" || cond == nil || cond.Reason != reasonNamespaceOwned {
		t.Errorf("status %+v condition %+v", got.Status, cond)
	}
}

func TestAMootWhoseNamespaceIsBeingDeletedWaitsForIt(t *testing.T) {
	leaving := ownedNamespace(selCrew)
	leaving.Finalizers = []string{"test.example/hold"}
	c := mootFakeClient(t, newMootNamed(selCrew, "*"), leaving)
	_ = c.Delete(context.Background(), leaving)
	r := &MootReconciler{Client: c}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: selCrew}}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.Moot{}
	_ = c.Get(context.Background(), types.NamespacedName{Name: selCrew}, got)
	if cond := availability(got); got.Status.Namespace != "" || cond == nil || cond.Reason != reasonNamespaceTerminating {
		t.Errorf("status %+v condition %+v", got.Status, cond)
	}
}

func TestAMootWithAPatternThatIsNotANamespaceNameSaysSo(t *testing.T) {
	got, _ := reconcileNew(t, newMootNamed("Has.Dots", "*"))
	if cond := availability(got); got.Status.Namespace != "" || cond == nil || cond.Reason != reasonNamespaceInvalidName {
		t.Errorf("status %+v condition %+v", got.Status, cond)
	}
}

func TestADefaultMootUsesTheNamespaceOfItsNameAndLabelsItWithTheMootOnly(t *testing.T) {
	c := mootFakeClient(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: mootTestLegacy}}, mootCrewIn(mootTestLegacy, selCrew))
	moot, err := ensureMoot(context.Background(), c, mootTestLegacy)
	if err != nil || moot.Name != mootTestLegacy || moot.Spec.AdoptNamespace || moot.Spec.NamespacePattern != "*" {
		t.Fatalf("%+v %v", moot, err)
	}
	r := &MootReconciler{Client: c}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: mootTestLegacy}}); err != nil {
		t.Fatal(err)
	}
	got, err := mootOf(context.Background(), c, mootTestLegacy)
	if err != nil || got == nil || got.Status.NamespaceOrigin != kubemootv1alpha1.MootNamespaceUsed {
		t.Fatalf("%+v %v", got, err)
	}
	ns := &corev1.Namespace{}
	_ = c.Get(context.Background(), types.NamespacedName{Name: mootTestLegacy}, ns)
	requireMootLabelOnly(t, ns, mootTestLegacy)
}

// requireMootLabelOnly checks that a namespace names its Moot and does not carry the managed-by half of the
// deletion gate.
func requireMootLabelOnly(t *testing.T, ns *corev1.Namespace, moot string) {
	t.Helper()
	if ns.Labels[kubemootv1alpha1.MootNamespaceLabel] != moot {
		t.Errorf("the namespace does not name its Moot: %v", ns.Labels)
	}
	if _, has := ns.Labels[labelManagedBy]; has || ownsNamespaceLabels(ns, moot) {
		t.Errorf("a default Moot must never set managed-by, the other half of the deletion gate: %v", ns.Labels)
	}
}

// Deleting a default Moot deletes its crews and what it made, and leaves the namespace it only uses.
func TestDeletingADefaultMootKeepsTheNamespaceItUses(t *testing.T) {
	c := mootFakeClient(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: mootTestLegacy}})
	moot, err := ensureMoot(context.Background(), c, mootTestLegacy)
	if err != nil {
		t.Fatal(err)
	}
	r := &MootReconciler{Client: c}
	key := types.NamespacedName{Name: moot.Name}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	stored := &kubemootv1alpha1.Moot{}
	_ = c.Get(context.Background(), key, stored)
	if err := c.Delete(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), key, &kubemootv1alpha1.Moot{}); !apierrors.IsNotFound(err) {
		t.Errorf("the Moot goes: %v", err)
	}
	ns := &corev1.Namespace{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: mootTestLegacy}, ns); err != nil || !ns.DeletionTimestamp.IsZero() {
		t.Errorf("the namespace a default Moot uses must stay: %v", err)
	}
}

// Even a namespace that carries both labels is kept when the Moot only uses it: the origin says so.
func TestAMootThatOnlyUsesANamespaceNeverDeletesItEvenWithBothLabels(t *testing.T) {
	d := newDeletionRig(t, ownedNamespace(mootTestNamespace), kubemootv1alpha1.MootNamespaceUsed)
	d.reconcile(t)
	if !d.namespaceExists(t) || d.mootExists(t) {
		t.Errorf("namespace kept %v, moot gone %v", d.namespaceExists(t), !d.mootExists(t))
	}
}

func TestAnExistingDefaultMootIsFoundNotMadeAgain(t *testing.T) {
	c := mootFakeClient(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: mootTestLegacy}})
	first, err := ensureMoot(context.Background(), c, mootTestLegacy)
	if err != nil {
		t.Fatal(err)
	}
	stored := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: mootTestLegacy}, stored); err != nil {
		t.Fatal(err)
	}
	again, err := ensureMoot(context.Background(), c, mootTestLegacy)
	if err != nil || again.Name != first.Name || again.Status.Namespace != mootTestLegacy {
		t.Errorf("%+v %v", again, err)
	}
}

func TestADefaultMootNeverTakesTheNameOfAMootThatOwnsAnotherNamespace(t *testing.T) {
	declared := newMootNamed(mootTestTeamKey, mootTestPattern)
	declared.Status.Namespace = "moot-team"
	c := mootFakeClient(t, declared)
	if _, err := ensureMoot(context.Background(), c, mootTestTeamKey); err == nil {
		t.Fatal("the name is taken by a declared Moot of another namespace")
	}
}

func mootCrewIn(namespace, name string) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
}

// A declared Moot whose status the reader has not seen yet still owns the namespace its label names: no
// default Moot is made over it, and the crew goes on with the declared one.
func TestNoDefaultMootIsMadeOverANamespaceLabelledForADeclaredMoot(t *testing.T) {
	declared := newMootNamed(selCrew, mootTestPattern) // status not cached yet
	labelled := ownedNamespace(mootTestPilotNS)
	labelled.Labels[kubemootv1alpha1.MootNamespaceLabel] = selCrew
	c := mootFakeClient(t, declared, labelled)
	got, err := ensureMoot(context.Background(), c, mootTestPilotNS)
	if err != nil || got == nil || got.Name != selCrew || got.Status.Namespace != mootTestPilotNS {
		t.Fatalf("%+v %v", got, err)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Name: mootTestPilotNS}, &kubemootv1alpha1.Moot{}); !apierrors.IsNotFound(err) {
		t.Errorf("a default Moot was made over the declared one's namespace: %v", err)
	}
}

func TestANamespaceLabelledForAMootThatIsGoneMakesNoDefaultMoot(t *testing.T) {
	labelled := ownedNamespace(mootTestPilotNS)
	labelled.Labels[kubemootv1alpha1.MootNamespaceLabel] = mootTestGone
	c := mootFakeClient(t, labelled)
	if _, err := ensureMoot(context.Background(), c, mootTestPilotNS); err == nil {
		t.Fatal("a label naming a Moot that does not exist is an error, not a reason to make another")
	}
}

func TestAMootNeverOwnsAKubernetesSystemNamespace(t *testing.T) {
	for _, name := range []string{testKubeSystemNS, "kube-public", "kube-node-lease"} {
		m := newMootNamed(name, "*")
		m.Spec.AdoptNamespace = true
		got, c := reconcileNew(t, m, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
		if cond := availability(got); got.Status.Namespace != "" || cond == nil || cond.Reason != reasonNamespaceProtected {
			t.Errorf("%s: status %+v condition %+v", name, got.Status, cond)
		}
		ns := &corev1.Namespace{}
		_ = c.Get(context.Background(), types.NamespacedName{Name: name}, ns)
		if ns.Labels[kubemootv1alpha1.MootNamespaceLabel] != "" {
			t.Errorf("%s was labelled: %v", name, ns.Labels)
		}
	}
	// default may hold crews, so it may be adopted; it is never deleted.
	m := newMootNamed(testDefaultNS, "*")
	m.Spec.AdoptNamespace = true
	if got, _ := reconcileNew(t, m, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testDefaultNS}}); got.Status.Namespace != testDefaultNS {
		t.Errorf("default was not adopted: %+v", got.Status)
	}
}

func TestNoMootOwnsTheNamespaceNamedByAnEmptyString(t *testing.T) {
	c := mootFakeClient(t, newMootNamed(mootTestRefused, "*")) // status.namespace is empty
	if got, err := mootOf(context.Background(), c, ""); err != nil || got != nil {
		t.Fatalf("%+v %v", got, err)
	}
}
