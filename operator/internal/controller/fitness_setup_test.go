package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const (
	setupTrial      = "diag-1"
	setupNS         = "crew-pilot"
	setupUID        = "uid-1"
	setupCrew       = "pilot"
	setupWeb        = "web"
	setupPod        = "Pod"
	setupPSA        = "pod-security.kubernetes.io/enforce"
	setupApp        = "app"
	setupOld        = "uid-0"
	setupOwner      = "owner"
	setupBroken     = "broken"
	setupNSKey      = "namespace"
	setupKubernetes = "kubernetes"
)

// diagnosisScenario is a healthy Deployment, then a change that breaks its readiness.
const diagnosisScenario = `DESCRIPTION which workload fails
DEFINE CONST QUESTION AS "Which workload in ${SANDBOX} is failing, and why?"
SETUP
  STEP healthy
    APPLY
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: web
      spec:
        replicas: 1
        template:
          spec:
            containers:
              - name: web
                image: registry.example/web:1@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
    WAIT Deployment/web FOR Available=True TIMEOUT 1m
  STEP breaking-change
    APPLY
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: web
      spec:
        template:
          spec:
            containers:
              - name: web
                image: registry.example/web:2@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ed
    WAIT Pod -l app=web,rev=broken FOR Ready=False
ASSERT(synthesis CONTAINS "web")
`

func setupScheme(t *testing.T) *runtime.Scheme {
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

func setupTrialCF(content string) *kubemootv1alpha1.CrewFitness {
	return &kubemootv1alpha1.CrewFitness{
		ObjectMeta: metav1.ObjectMeta{Name: setupTrial, Namespace: setupNS, UID: setupUID},
		Spec:       kubemootv1alpha1.CrewFitnessSpec{CrewRef: setupCrew, TestRef: "diag", TestContent: content},
		Status:     kubemootv1alpha1.CrewFitnessStatus{Phase: kubemootv1alpha1.CrewFitnessPhasePending},
	}
}

func setupReconciler(t *testing.T, cf *kubemootv1alpha1.CrewFitness, objs ...client.Object) (*CrewFitnessReconciler, client.Client) {
	t.Helper()
	cli := fake.NewClientBuilder().WithScheme(setupScheme(t)).
		WithObjects(append([]client.Object{cf}, objs...)...).
		WithStatusSubresource(&kubemootv1alpha1.CrewFitness{}).Build()
	return &CrewFitnessReconciler{Client: cli, Scheme: cli.Scheme(), ConfigCache: NewConfigCache(), FixtureClient: sameClient(cli)}, cli
}

// sameClient stands in for the client that acts as the fixture identity: the fake cluster has no RBAC.
func sameClient(cli client.Client) func(context.Context, string) (client.Client, error) {
	return func(context.Context, string) (client.Client, error) { return cli, nil }
}

func gate(t *testing.T, r *CrewFitnessReconciler, cf *kubemootv1alpha1.CrewFitness) (bool, time.Duration) {
	t.Helper()
	done, res, err := r.setupGate(context.Background(), cf, cf.Spec.TestContent)
	if err != nil {
		t.Fatalf("setupGate: %v", err)
	}
	return done, res.RequeueAfter
}

// condTarget names the fixture object setCondition acts on.
type condTarget struct{ apiVersion, kind, name, ns string }

// setCondition gives a fixture object the status a controller would: the fake cluster runs none.
func setCondition(t *testing.T, cli client.Client, target condTarget, condType, status string) {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(target.apiVersion)
	obj.SetKind(target.kind)
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: target.ns, Name: target.name}, obj); err != nil {
		t.Fatalf("get %s/%s: %v", target.kind, target.name, err)
	}
	err := unstructured.SetNestedSlice(obj.Object, []any{map[string]any{"type": condType, "status": status, "reason": "Test"}}, "status", "conditions")
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.Status().Update(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
}

func getDeployment(t *testing.T, cli client.Client, ns string) *unstructured.Unstructured {
	t.Helper()
	d := &unstructured.Unstructured{}
	d.SetAPIVersion("apps/v1")
	d.SetKind("Deployment")
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: setupWeb}, d); err != nil {
		t.Fatalf("the Deployment is not in %s: %v", ns, err)
	}
	return d
}

func TestSetupStepApplied_SandboxIsLabelledAndFixtureLivesOnlyThere(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, cli := setupReconciler(t, cf)
	done, requeue := gate(t, r, cf)
	if !done || requeue != setupPollInterval {
		t.Fatalf("the first wait is not met, so the gate holds and looks again: done=%v requeue=%v", done, requeue)
	}
	sandbox := sandboxName(cf)
	assertNamespaceCarriesTheTrial(t, cli, sandbox)
	assertFixtureOnlyInSandbox(t, cli, cf, sandbox)
}

func assertNamespaceCarriesTheTrial(t *testing.T, cli client.Client, sandbox string) {
	t.Helper()
	ns := &corev1.Namespace{}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: sandbox}, ns); err != nil {
		t.Fatalf("no sandbox namespace: %v", err)
	}
	if ns.Labels[labelFitnessTrial] != setupTrial || ns.Labels[labelFitnessTrialNamespace] != setupNS ||
		ns.Labels[labelFitnessSandbox] != valueTrue || ns.Labels[setupPSA] != sandboxPodSecurity {
		t.Errorf("the sandbox is not labelled with the trial: %v", ns.Labels)
	}
	if _, ok := ns.Labels[kubemootv1alpha1.MootNamespaceLabel]; ok {
		t.Error("a sandbox must carry no moot label, or a Moot's deletion could reach it")
	}
}

func assertSetupWaitingOnHealthy(t *testing.T, st *kubemootv1alpha1.CrewFitnessSetup) {
	t.Helper()
	if st == nil || st.Phase != kubemootv1alpha1.CrewFitnessSetupRunning || st.Done != 1 || st.Step != "healthy" || st.WaitingSince == nil {
		t.Fatalf("status.setup should say the apply is done and the wait is on: %+v", st)
	}
	if !strings.Contains(st.Message, "Deployment/web Available=True") {
		t.Errorf("the status does not say what it waits for: %q", st.Message)
	}
}

func assertFixtureOnlyInSandbox(t *testing.T, cli client.Client, cf *kubemootv1alpha1.CrewFitness, sandbox string) {
	t.Helper()
	d := getDeployment(t, cli, sandbox)
	if d.GetLabels()[labelFitnessFixture] != valueTrue {
		t.Errorf("the fixture is not marked: %v", d.GetLabels())
	}
	if !controllerutil.ContainsFinalizer(cf, crewFitnessSandboxFinalizer) {
		t.Error("the CrewFitness holds no finalizer, so the sandbox delete is not owed")
	}
	assertSetupWaitingOnHealthy(t, cf.Status.Setup)
	// Nothing was written outside the sandbox.
	var all unstructured.UnstructuredList
	all.SetAPIVersion("apps/v1")
	all.SetKind("DeploymentList")
	if err := cli.List(context.Background(), &all, client.InNamespace(setupNS)); err != nil || len(all.Items) != 0 {
		t.Errorf("a fixture reached the crew's own namespace: %v %v", all.Items, err)
	}
}

func brokenPod(sandbox string) *unstructured.Unstructured {
	pod := &unstructured.Unstructured{Object: map[string]any{}}
	pod.SetAPIVersion("v1")
	pod.SetKind(setupPod)
	pod.SetName("web-x")
	pod.SetNamespace(sandbox)
	pod.SetLabels(map[string]string{setupApp: setupWeb, "rev": setupBroken})
	return pod
}

func TestSetupConditionMet_NextStepChangesTheObjectThenReady(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, cli := setupReconciler(t, cf)
	gate(t, r, cf)
	sandbox := sandboxName(cf)
	setCondition(t, cli, condTarget{"apps/v1", "Deployment", "web", sandbox}, "Available", "True")

	done, _ := gate(t, r, cf)
	if !done {
		t.Fatal("the second wait (a broken Pod) is not met yet, so the gate still holds")
	}
	image, _, _ := unstructured.NestedSlice(getDeployment(t, cli, sandbox).Object, "spec", "template", "spec", "containers")
	if got := image[0].(map[string]any)["image"]; got != "registry.example/web:2@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ed" {
		t.Errorf("the breaking change was not applied over the healthy object: image %v", got)
	}
	if cf.Status.Setup.Done != 3 || cf.Status.Setup.Step != "breaking-change" {
		t.Errorf("want 3 operations done, in breaking-change: %+v", cf.Status.Setup)
	}

	pod := brokenPod(sandbox)
	if err := cli.Create(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	setCondition(t, cli, condTarget{"v1", setupPod, "web-x", sandbox}, "Ready", "False")
	done, _ = gate(t, r, cf)
	if done || cf.Status.Setup.Phase != kubemootv1alpha1.CrewFitnessSetupReady || cf.Status.Setup.Done != 4 {
		t.Fatalf("every condition is met, so the setup is Ready and the runner may start: done=%v %+v", done, cf.Status.Setup)
	}
	// A pass after Ready changes nothing.
	if done, _ = gate(t, r, cf); done {
		t.Error("a ready setup must let the Job be created")
	}
}

func TestSetupConditionNeverMet_FailsTheTrialWithTheCause(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, cli := setupReconciler(t, cf)
	gate(t, r, cf)
	setCondition(t, cli, condTarget{"apps/v1", "Deployment", "web", sandboxName(cf)}, "Available", "False")

	// Not yet at the timeout: the setup keeps waiting and says what it sees.
	if done, requeue := gate(t, r, cf); !done || requeue == 0 || cf.Status.Phase == kubemootv1alpha1.CrewFitnessPhaseError {
		t.Fatalf("a wait inside its safety timeout must not fail: done=%v requeue=%v phase=%s", done, requeue, cf.Status.Phase)
	}
	if !strings.Contains(cf.Status.Setup.Message, "Available=False (Test)") {
		t.Errorf("the message does not say what is seen: %q", cf.Status.Setup.Message)
	}

	past := metav1.NewTime(time.Now().Add(-2 * time.Minute))
	cf.Status.Setup.WaitingSince = &past
	if done, _ := gate(t, r, cf); !done {
		t.Fatal("a failed setup stops the gate")
	}
	if cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError || cf.Status.Setup.Phase != kubemootv1alpha1.CrewFitnessSetupFailed {
		t.Fatalf("the trial must be in Error with a failed setup: %s %+v", cf.Status.Phase, cf.Status.Setup)
	}
	for _, want := range []string{`step "healthy"`, "the condition never came", "Deployment/web Available=True", "within 1m0s", "Available=False"} {
		if !strings.Contains(cf.Status.Error, want) {
			t.Errorf("status.error %q does not say %q", cf.Status.Error, want)
		}
	}
}

func TestSetupRefusedScenario_NothingIsCreated(t *testing.T) {
	bad := strings.Replace(diagnosisScenario, "      metadata:\n        name: web\n      spec:\n        replicas: 1",
		"      metadata:\n        name: web\n        namespace: kube-system\n      spec:\n        replicas: 1", 1)
	cf := setupTrialCF(bad)
	r, cli := setupReconciler(t, cf)
	if done, _ := gate(t, r, cf); !done || cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError ||
		!strings.Contains(cf.Status.Error, `names namespace "kube-system"`) {
		t.Fatalf("a cross-namespace fixture must fail the trial: %s %q", cf.Status.Phase, cf.Status.Error)
	}
	var nss corev1.NamespaceList
	if err := cli.List(context.Background(), &nss); err != nil || len(nss.Items) != 0 {
		t.Errorf("a refused scenario must create no sandbox: %v %v", nss.Items, err)
	}
}

func TestSetupNoSetup_GateIsOpen(t *testing.T) {
	cf := setupTrialCF("DESCRIPTION x\nDEFINE CONST QUESTION AS \"q\"\n")
	r, cli := setupReconciler(t, cf)
	if done, _ := gate(t, r, cf); done || cf.Status.Setup != nil {
		t.Fatalf("a scenario with no setup starts at once: done=%v setup=%+v", done, cf.Status.Setup)
	}
	var nss corev1.NamespaceList
	if err := cli.List(context.Background(), &nss); err != nil || len(nss.Items) != 0 {
		t.Errorf("no sandbox for a scenario with no setup: %v", nss.Items)
	}
}

func TestSetupSandboxOfAnotherName_IsLeftAlone(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxName(cf), Labels: map[string]string{setupOwner: "someone"}}}
	r, cli := setupReconciler(t, cf, foreign)
	if done, _ := gate(t, r, cf); !done || cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError ||
		!strings.Contains(cf.Status.Error, "not a fitness sandbox of this trial") {
		t.Fatalf("a namespace that is not this trial's sandbox must fail the trial: %s %q", cf.Status.Phase, cf.Status.Error)
	}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: foreign.Name}, &corev1.Namespace{}); err != nil {
		t.Errorf("the foreign namespace was touched: %v", err)
	}
}

func TestSetupStaleSandboxOfAnEarlierTrial_IsDeletedAndRecreated(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	stale := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxName(cf), Labels: map[string]string{
		labelFitnessSandbox: valueTrue, labelFitnessTrial: setupTrial, labelFitnessTrialNamespace: setupNS, labelFitnessTrialUID: setupOld}}}
	r, cli := setupReconciler(t, cf, stale)
	if done, _ := gate(t, r, cf); !done {
		t.Fatal("the gate holds while the earlier sandbox goes away")
	}
	err := cli.Get(context.Background(), types.NamespacedName{Name: stale.Name}, &corev1.Namespace{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("the earlier trial's sandbox was not deleted: %v", err)
	}
	gate(t, r, cf)
	ns := &corev1.Namespace{}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: stale.Name}, ns); err != nil || ns.Labels[labelFitnessTrialUID] != setupUID {
		t.Errorf("the sandbox is not recreated for this trial: %v %v", err, ns.Labels)
	}
}

func TestSetupCleanup_TrialEndDeletesTheSandboxAndReleasesTheFinalizer(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, cli := setupReconciler(t, cf)
	gate(t, r, cf)
	cf.Status.Phase = kubemootv1alpha1.CrewFitnessPhasePassed
	if err := r.releaseSandbox(context.Background(), cf); err != nil {
		t.Fatal(err)
	}
	err := cli.Get(context.Background(), types.NamespacedName{Name: sandboxName(cf)}, &corev1.Namespace{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("the sandbox outlives the trial: %v", err)
	}
	if controllerutil.ContainsFinalizer(cf, crewFitnessSandboxFinalizer) {
		t.Error("the finalizer is still on the CrewFitness")
	}
	// A second release is a no-op.
	if err := r.releaseSandbox(context.Background(), cf); err != nil {
		t.Errorf("release twice: %v", err)
	}
}

func TestSetupCleanup_DeletionOfTheCrewFitnessDeletesTheSandbox(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, cli := setupReconciler(t, cf)
	gate(t, r, cf)
	if err := cli.Delete(context.Background(), cf); err != nil {
		t.Fatal(err)
	}
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: setupNS, Name: setupTrial}, cf); err != nil {
		t.Fatalf("the CrewFitness must be held by its finalizer: %v", err)
	}
	if _, err := r.finalizeTrial(context.Background(), cf); err != nil {
		t.Fatal(err)
	}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: sandboxName(cf)}, &corev1.Namespace{}); !apierrors.IsNotFound(err) {
		t.Errorf("deleting the CrewFitness left the sandbox: %v", err)
	}
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: setupNS, Name: setupTrial}, cf); !apierrors.IsNotFound(err) {
		t.Errorf("the CrewFitness is still held after its sandbox was deleted: %v", err)
	}
}

func TestSetupCleanup_NeverDeletesANamespaceThatIsNotItsSandbox(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxName(cf)}}
	r, cli := setupReconciler(t, cf, foreign)
	controllerutil.AddFinalizer(cf, crewFitnessSandboxFinalizer)
	if err := r.releaseSandbox(context.Background(), cf); err != nil {
		t.Fatal(err)
	}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: foreign.Name}, &corev1.Namespace{}); err != nil {
		t.Errorf("a namespace without the trial's labels was deleted: %v", err)
	}
}

func TestSetupSandboxName_IsValidShortAndPerTrial(t *testing.T) {
	long := setupTrialCF("")
	long.Name = strings.Repeat("a", 120)
	other := setupTrialCF("")
	other.Namespace = "crew-other"
	if n := sandboxName(long); len(n) > 63 || !strings.HasPrefix(n, "fx-") {
		t.Errorf("sandbox name %q is not a valid namespace name", n)
	}
	if sandboxName(setupTrialCF("")) == sandboxName(other) {
		t.Error("two Moots' trials of one name must not share a sandbox")
	}
}

func TestDecodeFixture_RefusesWhatIsNotASandboxFixture(t *testing.T) {
	cases := map[string]string{
		setupNSKey:    "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  namespace: other\n",
		"clusterrole": "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: x\n",
		"secret":      "apiVersion: v1\nkind: Secret\nmetadata:\n  name: x\n",
	}
	for name, raw := range cases {
		_, err := decodeFixture(fitnessscriptManifest(raw), "fx-1")
		if err == nil || !permanentFixtureError(err) {
			t.Errorf("%s: want a permanent refusal, got %v", name, err)
		}
	}
	obj, err := decodeFixture(fitnessscriptManifest("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  namespace: ${SANDBOX}\n"), "fx-1")
	if err != nil || obj.GetNamespace() != "fx-1" {
		t.Errorf("the placeholder namespace is the sandbox: %v %v", obj, err)
	}
}

func TestWaitObservation_ByStateOnly(t *testing.T) {
	if (waitObservation{}).satisfied() {
		t.Error("nothing found is not a met condition")
	}
	if !(waitObservation{Found: 2, Met: 2}).satisfied() || (waitObservation{Found: 2, Met: 1}).satisfied() {
		t.Error("every matched object must show the condition")
	}
	now := time.Now()
	earlier := now.Add(-time.Minute)
	if waitTimedOut(nil, now, time.Second) || !waitTimedOut(&earlier, now, time.Minute) || waitTimedOut(&earlier, now, time.Hour) {
		t.Error("the safety timeout counts from the first look")
	}
}

func fitnessscriptManifest(raw string) fitnessscript.SetupManifest {
	return fitnessscript.SetupManifest{Kind: "x", Name: "x", Raw: raw}
}

func TestSetupSandboxName_IsADNSLabelForAnyCrewFitnessName(t *testing.T) {
	for _, name := range []string{"suite.script.1", strings.Repeat("A", 80) + ".x", "a--", "A.B"} {
		cf := setupTrialCF("")
		cf.Name = name
		sandbox := sandboxName(cf)
		if errs := validation.IsDNS1123Label(sandbox); len(errs) > 0 {
			t.Errorf("CrewFitness %q gives sandbox %q, not a namespace name: %v", name, sandbox, errs)
		}
		if errs := validation.IsValidLabelValue(trialLabel(name)); len(errs) > 0 {
			t.Errorf("CrewFitness %q gives trial label %q, not a label value: %v", name, trialLabel(name), errs)
		}
	}
}

func TestSetupSandboxHasItsQuotaAndNetworkPolicy_AlsoAfterACrashBetweenThem(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	// The namespace exists, labelled for this trial, and the operator stopped before the quota.
	half := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxName(cf), Labels: map[string]string{
		labelFitnessSandbox: valueTrue, labelFitnessTrial: trialLabel(setupTrial), labelFitnessTrialNamespace: setupNS,
		labelFitnessTrialUID: setupUID}}}
	r, cli := setupReconciler(t, cf, half)
	gate(t, r, cf)
	key := types.NamespacedName{Namespace: half.Name, Name: sandboxQuotaName}
	if err := cli.Get(context.Background(), key, &corev1.ResourceQuota{}); err != nil {
		t.Errorf("a sandbox the operator left half made must get its quota: %v", err)
	}
	np := &networkingv1.NetworkPolicy{}
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: half.Name, Name: sandboxPolicy}, np); err != nil {
		t.Fatalf("a sandbox must get its network policy: %v", err)
	}
	if len(np.Spec.Ingress) != 1 || len(np.Spec.Egress) != 2 || np.Spec.Ingress[0].From[0].NamespaceSelector != nil {
		t.Errorf("the policy must admit only the sandbox's own pods in, and its own pods and DNS out: %+v", np.Spec)
	}
}

func TestSetupSandboxTerminating_OwnIsAFailureEarlierOneWaitsUnderASafetyTimeout(t *testing.T) {
	now := metav1.Now()
	own := func(uid string) *corev1.Namespace {
		cf := setupTrialCF("")
		return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxName(cf), DeletionTimestamp: &now,
			Finalizers: []string{setupKubernetes}, Labels: map[string]string{
				labelFitnessSandbox: valueTrue, labelFitnessTrial: trialLabel(setupTrial), labelFitnessTrialNamespace: setupNS,
				labelFitnessTrialUID: uid}}}
	}
	cf := setupTrialCF(diagnosisScenario)
	r, _ := setupReconciler(t, cf, own(setupUID))
	if done, _ := gate(t, r, cf); !done || cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError ||
		!strings.Contains(cf.Status.Error, "sandbox namespace was deleted while its setup ran") {
		t.Fatalf("the trial's own sandbox deleted under it must fail the trial: %s %q", cf.Status.Phase, cf.Status.Error)
	}
	assertEarlierSandboxWaitsThenFails(t, own(setupOld))
}

func assertEarlierSandboxWaitsThenFails(t *testing.T, earlier *corev1.Namespace) {
	t.Helper()
	cf := setupTrialCF(diagnosisScenario)
	r, _ := setupReconciler(t, cf, earlier)
	if done, requeue := gate(t, r, cf); !done || requeue == 0 || cf.Status.Phase == kubemootv1alpha1.CrewFitnessPhaseError ||
		!strings.Contains(cf.Status.Setup.Message, "earlier trial") {
		t.Fatalf("an earlier trial's sandbox still terminating holds the setup: %v %+v", done, cf.Status.Setup)
	}
	past := metav1.NewTime(time.Now().Add(-10 * time.Minute))
	cf.Status.Setup.WaitingSince = &past
	if done, _ := gate(t, r, cf); !done || cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError ||
		!strings.Contains(cf.Status.Error, "did not finish terminating") {
		t.Fatalf("a sandbox that never finishes terminating must fail the trial after the safety timeout: %s %q", cf.Status.Phase, cf.Status.Error)
	}
}

func TestSetupRefusesFinalizersAndOwnerReferencesInAFixture(t *testing.T) {
	for _, field := range []string{"finalizers: [example.com/hold]", "ownerReferences: [{apiVersion: v1, kind: ConfigMap, name: x, uid: u}]"} {
		scenario := "DESCRIPTION d\nSETUP\n  STEP a\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        name: x\n        " + field + "\n"
		if ft := fitnessscript.ParseFitnessTest(scenario); ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "finalizers or metadata.ownerReferences") {
			t.Errorf("the parser must refuse %q: %v", field, ft.SetupErr)
		}
		_, err := decodeFixture(fitnessscriptManifest("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  "+field+"\n"), "fx-1")
		if !permanentFixtureError(err) {
			t.Errorf("the writer must refuse %q: %v", field, err)
		}
	}
}

func TestSetupOperationsChangedMidTrial_FailsTheTrial(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, _ := setupReconciler(t, cf)
	gate(t, r, cf)
	cf.Spec.TestContent = strings.Replace(diagnosisScenario, "    WAIT Deployment/web FOR Available=True TIMEOUT 1m\n", "", 1)
	if done, _ := gate(t, r, cf); !done || !strings.Contains(cf.Status.Error, "changed while the trial ran") {
		t.Fatalf("a setup that changed under a persisted count must fail the trial: %q", cf.Status.Error)
	}
}

func TestSetupEachFinishedOperationIsWrittenToStatusBeforeTheNext(t *testing.T) {
	scenario := "DESCRIPTION d\nSETUP\n  STEP a\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        name: one\n" +
		"  STEP b\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        name: two\n    WAIT Pod/never FOR Ready=True\n"
	cf := setupTrialCF(scenario)
	updates := 0
	cli := fake.NewClientBuilder().WithScheme(setupScheme(t)).WithObjects(cf).
		WithStatusSubresource(&kubemootv1alpha1.CrewFitness{}).
		WithInterceptorFuncs(interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, sub string,
			obj client.Object, opts ...client.SubResourceUpdateOption) error {
			updates++
			return c.SubResource(sub).Update(ctx, obj, opts...)
		}}).Build()
	r := &CrewFitnessReconciler{Client: cli, Scheme: cli.Scheme(), ConfigCache: NewConfigCache(), FixtureClient: sameClient(cli)}
	gate(t, r, cf)
	if updates != 3 {
		t.Errorf("two finished applies and the pending wait are three status writes, got %d", updates)
	}
}

func TestSetupFixturesAreAppliedAsTheSandboxsFixtureIdentity(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	cli := fake.NewClientBuilder().WithScheme(setupScheme(t)).WithObjects(cf).WithStatusSubresource(&kubemootv1alpha1.CrewFitness{}).Build()
	var token string
	r := &CrewFitnessReconciler{Client: cli, Scheme: cli.Scheme(), ConfigCache: NewConfigCache(),
		FixtureClient: func(_ context.Context, tok string) (client.Client, error) { token = tok; return cli, nil }}
	gate(t, r, cf)
	sandbox := sandboxName(cf)
	sa := &corev1.ServiceAccount{}
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: sandbox, Name: fixtureAccountName}, sa); err != nil {
		t.Fatalf("no fixture ServiceAccount in the sandbox: %v", err)
	}
	rb := &rbacv1.RoleBinding{}
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: sandbox, Name: fixtureAccountName}, rb); err != nil {
		t.Fatalf("no fixture RoleBinding: %v", err)
	}
	if rb.RoleRef.Kind != "ClusterRole" || rb.RoleRef.Name != fixturesClusterRole || len(rb.Subjects) != 1 ||
		rb.Subjects[0].Name != fixtureAccountName || rb.Subjects[0].Namespace != sandbox {
		t.Errorf("the fixture identity must be bound to the fixtures ClusterRole in the sandbox, and only it: %+v", rb)
	}
	if token == "" && r.FixtureClient == nil {
		t.Error("no token was asked for")
	}
}

func TestSetupCrewReadsTheSandboxThroughABindingToTheNamedRole(t *testing.T) {
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: setupNS},
		Spec: kubemootv1alpha1.AgentSpec{Deployment: &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: testAgentAccount}}}
	server := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: "m", Namespace: setupNS},
		Spec: kubemootv1alpha1.MCPServerSpec{ServiceAccountName: "k8s-mcp"}}
	plain := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: "n", Namespace: setupNS}}
	for _, tc := range []struct{ role, want string }{{"", defaultSandboxReadRole}, {testReadRole, testReadRole}} {
		cf := setupTrialCF(diagnosisScenario)
		cf.Spec.SandboxReadRole = tc.role
		r, cli := setupReconciler(t, cf, agent.DeepCopy(), server.DeepCopy(), plain.DeepCopy())
		r.SandboxReadRoles = []string{defaultSandboxReadRole, testReadRole}
		gate(t, r, cf)
		rb := &rbacv1.RoleBinding{}
		if err := cli.Get(context.Background(), types.NamespacedName{Namespace: sandboxName(cf), Name: readBindingName}, rb); err != nil {
			t.Fatalf("no read binding: %v", err)
		}
		if rb.RoleRef.Name != tc.want || rb.RoleRef.Kind != "ClusterRole" {
			t.Errorf("read role = %s/%s, want ClusterRole %s", rb.RoleRef.Kind, rb.RoleRef.Name, tc.want)
		}
		if len(rb.Subjects) != 2 || rb.Subjects[0].Name != testAgentAccount || rb.Subjects[1].Name != "k8s-mcp" || rb.Subjects[0].Namespace != setupNS {
			t.Errorf("the binding must name the crew's agent and MCP server accounts, each once: %+v", rb.Subjects)
		}
	}
}

func TestSetupCrewWithNoAccountsGetsNoReadBinding(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	r, cli := setupReconciler(t, cf)
	gate(t, r, cf)
	err := cli.Get(context.Background(), types.NamespacedName{Namespace: sandboxName(cf), Name: readBindingName}, &rbacv1.RoleBinding{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("no account to bind means no binding: %v", err)
	}
}

func TestSetupIdentityNotYetAllowed_WaitsThenFailsNamingTheRole(t *testing.T) {
	cf := setupTrialCF(diagnosisScenario)
	cli := fake.NewClientBuilder().WithScheme(setupScheme(t)).WithObjects(cf).WithStatusSubresource(&kubemootv1alpha1.CrewFitness{}).Build()
	deny := interceptor.Funcs{Apply: func(context.Context, client.WithWatch, runtime.ApplyConfiguration, ...client.ApplyOption) error {
		return apierrors.NewForbidden(schema.GroupResource{Resource: testDeploymentsResource}, "web", errors.New("no binding yet"))
	}}
	fc := interceptor.NewClient(fake.NewClientBuilder().WithScheme(setupScheme(t)).Build(), deny)
	r := &CrewFitnessReconciler{Client: cli, Scheme: cli.Scheme(), ConfigCache: NewConfigCache(),
		FixtureClient: func(context.Context, string) (client.Client, error) { return fc, nil }}
	if done, requeue := gate(t, r, cf); !done || requeue == 0 || cf.Status.Phase == kubemootv1alpha1.CrewFitnessPhaseError {
		t.Fatalf("a binding not yet in effect is waited out: done=%v requeue=%v phase=%s", done, requeue, cf.Status.Phase)
	}
	past := metav1.NewTime(time.Now().Add(-10 * time.Minute))
	cf.Status.Setup.WaitingSince = &past
	gate(t, r, cf)
	if cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError || !strings.Contains(cf.Status.Error, fixturesClusterRole) {
		t.Errorf("a missing ClusterRole must fail the trial and name it: %s %q", cf.Status.Phase, cf.Status.Error)
	}
}

func TestSetupPodSecurityRefusalIsTheScenariosFault(t *testing.T) {
	err := apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "p", errors.New(`violates PodSecurity "baseline:latest"`))
	if !permanentFixtureError(err) || rbacFixtureError(err) {
		t.Error("a Pod Security refusal must fail the trial at once, not be waited on as RBAC")
	}
}

const (
	testReadRole            = "sandbox-reader"
	testAgentAccount        = "agent-sa"
	testDeploymentsResource = "deployments"
)

func TestSetupReadRoleOutsideTheChartsListFailsNamingIt(t *testing.T) {
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: setupNS},
		Spec: kubemootv1alpha1.AgentSpec{Deployment: &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: testAgentAccount}}}
	for _, accounts := range [][]client.Object{{agent}, nil} {
		cf := setupTrialCF(diagnosisScenario)
		cf.Spec.SandboxReadRole = "cluster-admin"
		r, cli := setupReconciler(t, cf, accounts...)
		r.SandboxReadRoles = []string{defaultSandboxReadRole, testReadRole}
		gate(t, r, cf)
		st := cf.Status.Setup
		if cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError || st == nil || st.Phase != kubemootv1alpha1.CrewFitnessSetupFailed ||
			!strings.Contains(st.Message, `"cluster-admin"`) || !strings.Contains(st.Message, testReadRole) {
			t.Fatalf("a role outside the list fails the setup and names it and the allowed roles: %s %+v", cf.Status.Phase, st)
		}
		err := cli.Get(context.Background(), types.NamespacedName{Namespace: sandboxName(cf), Name: readBindingName}, &rbacv1.RoleBinding{})
		if !apierrors.IsNotFound(err) {
			t.Errorf("no binding to a refused role: %v", err)
		}
	}
}

func TestSetupForbiddenBindFailsNamingTheRole(t *testing.T) {
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: setupNS},
		Spec: kubemootv1alpha1.AgentSpec{Deployment: &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: testAgentAccount}}}
	cf := setupTrialCF(diagnosisScenario)
	cf.Spec.SandboxReadRole = testReadRole
	inner := fake.NewClientBuilder().WithScheme(setupScheme(t)).WithObjects(cf, agent).
		WithStatusSubresource(&kubemootv1alpha1.CrewFitness{}).Build()
	cli := interceptor.NewClient(inner, interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, o ...client.CreateOption) error {
		if rb, ok := obj.(*rbacv1.RoleBinding); ok && rb.Name == readBindingName {
			return apierrors.NewForbidden(schema.GroupResource{Resource: "rolebindings"}, rb.Name, errors.New("attempting to grant RBAC permissions not currently held"))
		}
		return c.Create(ctx, obj, o...)
	}})
	r := &CrewFitnessReconciler{Client: cli, Scheme: cli.Scheme(), ConfigCache: NewConfigCache(), FixtureClient: sameClient(cli),
		SandboxReadRoles: []string{testReadRole}}
	gate(t, r, cf)
	st := cf.Status.Setup
	if cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError || st == nil || st.Phase != kubemootv1alpha1.CrewFitnessSetupFailed ||
		!strings.Contains(st.Message, testReadRole) || !strings.Contains(st.Message, "fitness.sandboxReadRoles") {
		t.Errorf("a Forbidden bind fails the setup naming the role and the chart value, never a retry: %s %+v", cf.Status.Phase, st)
	}
}
