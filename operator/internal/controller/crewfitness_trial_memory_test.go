package controller

import (
	"context"
	"errors"
	"fmt"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/utils/ptr"
)

const trialCF = "nightly-1-0"

func trialCFObject(annotations map[string]string, phase kubemootv1alpha1.CrewFitnessPhase) *kubemootv1alpha1.CrewFitness {
	return &kubemootv1alpha1.CrewFitness{
		ObjectMeta: metav1.ObjectMeta{Name: trialCF, Namespace: testCrewTest, Annotations: annotations},
		Spec:       kubemootv1alpha1.CrewFitnessSpec{CrewRef: testCrewName, TestRef: "t"},
		Status:     kubemootv1alpha1.CrewFitnessStatus{Phase: phase},
	}
}

func trialCFReconciler(t *testing.T, p MemoryPurger, cf *kubemootv1alpha1.CrewFitness) (*CrewFitnessReconciler, client.Client) {
	t.Helper()
	scheme := reapScheme(t)
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cf).WithStatusSubresource(cf).Build()
	return &CrewFitnessReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache(),
		MemoryStore: fixedStore[MemoryPurger](p)}, cli
}

func getCF(t *testing.T, cli client.Client) *kubemootv1alpha1.CrewFitness {
	t.Helper()
	got := &kubemootv1alpha1.CrewFitness{}
	if err := cli.Get(context.Background(), client.ObjectKey{Name: trialCF, Namespace: testCrewTest}, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func reconcileCF(r *CrewFitnessReconciler) error {
	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKey{Name: trialCF, Namespace: testCrewTest}})
	return err
}

func TestACrewFitnessWithAScopeOfItsOwnIsHeldUntilTheScopeIsErased(t *testing.T) {
	p := &fakePurger{}
	r, cli := trialCFReconciler(t, p, trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhasePending))
	if err := r.holdTrialMemory(context.Background(), getCF(t, cli)); err != nil {
		t.Fatal(err)
	}
	if !controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
		t.Fatal("a trial with a scope of its own is held before it can write to it")
	}
	if len(p.prefixes) != 0 {
		t.Fatalf("holding erases nothing: %v", p.prefixes)
	}
}

func TestACrewFitnessInAnotherScopeIsNeverHeldNorErases(t *testing.T) {
	for name, annotations := range map[string]map[string]string{
		"the suite's shared scope": {trialScopeAnnotation: testBaseline},
		"the crew's own memory":    {trialScopeAnnotation: ""},
	} {
		p := &fakePurger{}
		cf := trialCFObject(annotations, kubemootv1alpha1.CrewFitnessPhasePassed)
		r, cli := trialCFReconciler(t, p, cf)
		if err := r.holdTrialMemory(context.Background(), cf); err != nil {
			t.Fatal(err)
		}
		if controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
			t.Errorf("%s: nothing of this trial is its own to erase", name)
		}
		cf.Finalizers = []string{crewFitnessTrialFinalizer} // even a finalizer an older release left
		if err := r.releaseTrialMemory(context.Background(), cf); err != nil || len(p.prefixes) != 0 {
			t.Errorf("%s: erased %v, %v", name, p.prefixes, err)
		}
	}
}

// A trial that ends erases its scope, once, and never the crew's own.
func TestATrialThatEndsErasesItsOwnScopeOnce(t *testing.T) {
	for _, phase := range []kubemootv1alpha1.CrewFitnessPhase{kubemootv1alpha1.CrewFitnessPhasePassed,
		kubemootv1alpha1.CrewFitnessPhaseFailed, kubemootv1alpha1.CrewFitnessPhaseError} {
		p := &fakePurger{}
		cf := trialCFObject(nil, phase)
		cf.Finalizers = []string{crewFitnessTrialFinalizer}
		r, cli := trialCFReconciler(t, p, cf)
		for range 3 {
			if err := reconcileCF(r); err != nil {
				t.Fatal(err)
			}
		}
		if want := testCrewName + "/" + trialCF; len(p.prefixes) != 1 || p.prefixes[0] != want {
			t.Fatalf("%s: erased %v, want exactly %s once", phase, p.prefixes, want)
		}
		if controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
			t.Fatalf("%s: the trial is let go once its scope is erased", phase)
		}
	}
}

func TestAnEraseThatFailsHoldsTheTrialAndRetries(t *testing.T) {
	p := &fakePurger{err: errors.New("store down")}
	cf := trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhasePassed)
	cf.Finalizers = []string{crewFitnessTrialFinalizer}
	r, cli := trialCFReconciler(t, p, cf)
	if err := reconcileCF(r); err == nil {
		t.Fatal("a failed erase is retried")
	}
	if !controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
		t.Fatal("the trial stays held while its scope may still hold facts")
	}
	p.err = nil
	if err := reconcileCF(r); err != nil {
		t.Fatal(err)
	}
	if controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
		t.Fatal("the store recovered: the trial is let go")
	}
}

// Deleting a CrewFitness that has not ended (a suite cancelled mid-run, a person's kubectl delete)
// erases its scope through the finalizer, once.
func TestDeletingARunningCrewFitnessErasesItsScope(t *testing.T) {
	p := &fakePurger{}
	cf := trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhaseRunning)
	cf.Finalizers = []string{crewFitnessTrialFinalizer}
	r, cli := trialCFReconciler(t, p, cf)
	if err := cli.Delete(context.Background(), cf); err != nil {
		t.Fatal(err)
	}
	if err := reconcileCF(r); err != nil {
		t.Fatal(err)
	}
	if want := testCrewName + "/" + trialCF; len(p.prefixes) != 1 || p.prefixes[0] != want {
		t.Fatalf("erased %v, want %s", p.prefixes, want)
	}
	if err := cli.Get(context.Background(), client.ObjectKey{Name: trialCF, Namespace: testCrewTest}, &kubemootv1alpha1.CrewFitness{}); err == nil {
		t.Fatal("the CrewFitness is gone once its scope is erased")
	}
}

func TestADeletedUnknownCrewFitnessIsNoWork(t *testing.T) {
	p := &fakePurger{}
	r, _ := trialCFReconciler(t, p, trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhasePassed))
	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKey{Name: "never-existed", Namespace: testCrewTest}})
	if err != nil || len(p.prefixes) != 0 {
		t.Fatalf("an unknown CrewFitness erases nothing: %v %v", err, p.prefixes)
	}
}

func TestANamespaceWithNoStoreHasNothingToEraseAndNothingHolds(t *testing.T) {
	cf := trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhasePassed)
	cf.Finalizers = []string{crewFitnessTrialFinalizer}
	r, cli := trialCFReconciler(t, nil, cf)
	if err := reconcileCF(r); err != nil {
		t.Fatal(err)
	}
	if controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
		t.Fatal("with no store the trial is not held for an erase nobody can make")
	}
}

func TestOnlyATrialWithItsOwnScopeTellsTheRunnerWhichTrial(t *testing.T) {
	spec := func() *corev1.PodSpec {
		return &corev1.PodSpec{Containers: []corev1.Container{{Name: componentFitnessRunner}, {Name: sidecarName}}}
	}
	s := spec()
	withTrial(s, trialCF)
	if got := s.Containers[0].Env; len(got) != 1 || got[0].Name != envTrial || got[0].Value != trialCF {
		t.Fatalf("the runner's env: %v", got)
	}
	if len(s.Containers[1].Env) != 0 {
		t.Fatalf("only the runner is told: %v", s.Containers[1].Env)
	}
	s = spec()
	withTrial(s, "")
	if len(s.Containers[0].Env) != 0 {
		t.Fatal("a trial in the crew's own memory sets no trial")
	}
}

// The gateway reads the trial only from the runner's verified identity, so a runner that has none
// (a door that verifies no token) is told no trial and asks as it always did.
func TestTheJobCarriesTheTrialOnlyWithAnIdentityToProveItWith(t *testing.T) {
	for name, c := range map[string]struct {
		id          *gatewayIdentity
		annotations map[string]string
		want        string
	}{
		"identity, own scope":     {&gatewayIdentity{}, nil, trialCF},
		"identity, shared scope":  {&gatewayIdentity{}, map[string]string{trialScopeAnnotation: testBaseline}, testBaseline},
		"identity, crew's memory": {&gatewayIdentity{}, map[string]string{trialScopeAnnotation: ""}, ""},
		"no identity, own scope":  {nil, nil, ""},
		"no identity, shared":     {nil, map[string]string{trialScopeAnnotation: testBaseline}, ""},
	} {
		cf := trialCFObject(c.annotations, kubemootv1alpha1.CrewFitnessPhasePending)
		r, cli := trialCFReconciler(t, &fakePurger{}, cf)
		if done, _, err := r.createFitnessJob(context.Background(), cf, "cf-job", "http://gw", "k.adl", "cm", c.id); done || err != nil {
			t.Fatalf("%s: %v %v %q", name, done, err, getCF(t, cli).Status.Error)
		}
		job := &batchv1.Job{}
		if err := cli.Get(context.Background(), client.ObjectKey{Name: "cf-job", Namespace: testCrewTest}, job); err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, e := range containerNamed(t, job.Spec.Template.Spec, componentFitnessRunner).Env {
			if e.Name == envTrial {
				got = e.Value
			}
		}
		if got != c.want {
			t.Errorf("%s: %s = %q, want %q", name, envTrial, got, c.want)
		}
	}
}

func TestATrialAlreadyRunningIsNotHeldAndAStoreThatRefusesLetsGo(t *testing.T) {
	cf := trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhaseRunning)
	r, cli := trialCFReconciler(t, &fakePurger{}, cf)
	if err := r.holdTrialMemory(context.Background(), cf); err != nil || controllerutil.ContainsFinalizer(getCF(t, cli), crewFitnessTrialFinalizer) {
		t.Fatalf("a trial that began before this release writes where it did: %v", err)
	}
	p := &fakePurger{err: fmt.Errorf("%w: status 400", mootstore.ErrRejected)}
	held := trialCFObject(nil, kubemootv1alpha1.CrewFitnessPhasePassed)
	held.Finalizers = []string{crewFitnessTrialFinalizer}
	r2, cli2 := trialCFReconciler(t, p, held)
	if err := reconcileCF(r2); err != nil || controllerutil.ContainsFinalizer(getCF(t, cli2), crewFitnessTrialFinalizer) {
		t.Fatalf("a store that refuses for good must not hold the CrewFitness: %v", err)
	}
}

func TestARunnerTheDoorCannotVerifyMarksTheTrialsNotIndependent(t *testing.T) {
	scheme := reapScheme(t)
	moot := mootWithAccess(testCrewTest, &kubemootv1alpha1.DiscussionAccess{TokenReview: ptr.To(false)})
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(moot).Build()
	r := &CrewFitnessSuiteReconciler{Client: cli, Scheme: scheme}
	suite := trialSuite(1)
	r.recordUnidentifiedRunner(context.Background(), suite)
	c := meta.FindStatusCondition(suite.Status.Conditions, kubemootv1alpha1.ConditionTrialsIndependent)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonNoVerifiedIdentity {
		t.Fatalf("condition %+v", c)
	}
	off := trialSuite(1)
	off.Spec.PurgeMemory = ptr.To(false)
	r.recordUnidentifiedRunner(context.Background(), off)
	if len(off.Status.Conditions) != 0 {
		t.Fatal("a suite that uses the crew's own memory has nothing to report")
	}
}
