/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// fitness_setup.go gives a trial the situation its scenario is judged against. A scenario's SETUP
// (operator/pkg/fitnessscript/setup.go) is applied before the question is asked: the operator creates a
// sandbox namespace labelled with the trial, applies the setup's manifests there, waits for each stated
// condition on the state of the cluster (never for a sleep), and only then starts the runner. The
// sandbox is deleted when the trial ends and when its CrewFitness is deleted, like the trial's memory
// scope. A wait whose condition never comes fails the trial after a safety timeout, with the cause in
// status.setup and status.error.
package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

// The operator writes no fixture itself. It makes a ServiceAccount in the sandbox, binds it to the
// chart's ClusterRole kubemoot-fitness-fixtures (the write verbs of the fixture kinds and nothing else),
// asks for a short token for it, and applies the fixtures as that identity. Binding a role needs the bind
// verb on that role, and the read role it binds to the crew's accounts, not the rights themselves.
// +kubebuilder:rbac:groups="",resources=resourcequotas,verbs=create
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=create
// +kubebuilder:rbac:groups="",resources=serviceaccounts/token,verbs=create
// The bind right on the fixtures role and the read roles is rendered by the chart from one list (fitness.sandboxReadRoles),
// which also feeds the operator's --fitness-sandbox-read-roles flag, so no kubebuilder marker holds a copy.

const (
	// crewFitnessSandboxFinalizer holds a CrewFitness whose trial has a sandbox namespace until the
	// namespace is deleted. A Namespace is cluster-scoped and cannot be owned by the namespaced
	// CrewFitness, so the finalizer is the record that the delete is still owed.
	crewFitnessSandboxFinalizer = "kubemoot.ai/trial-sandbox"

	// The labels of a sandbox namespace. It carries no kubemoot.ai/moot label and a managed-by value of
	// its own, so no Moot's namespace deletion ever reaches it.
	labelFitnessSandbox        = "kubemoot.ai/fitness-sandbox"
	labelFitnessTrial          = "kubemoot.ai/fitness-trial"
	labelFitnessTrialNamespace = "kubemoot.ai/fitness-trial-namespace"
	labelFitnessTrialUID       = "kubemoot.ai/fitness-trial-uid"

	// envSandbox names the sandbox namespace to the runner, which puts it where the scenario writes
	// the placeholder.
	envSandbox = "FITNESS_SANDBOX"

	// setupPollInterval is how often a wait looks at the state again. The wait ends on what it sees;
	// the interval only sets how soon a change is noticed.
	setupPollInterval = 2 * time.Second

	// fitnessSandboxManagedBy is the managed-by value of a sandbox. It is neither a Moot's value
	// ("kubemoot") nor the operator's own ("kubemoot-operator", which marks a namespace the operator
	// labelled for a crew), so neither a Moot's deletion nor a crew's label cleanup reaches a sandbox.
	fitnessSandboxManagedBy = "kubemoot-fitness"

	// maxSandboxLabelName is how much of the CrewFitness name the trial label and the namespace name
	// carry: a label value and a namespace name are at most 63 characters. The hash in the namespace
	// name keeps two trials with the same start apart.
	maxSandboxLabelName = 44

	// fixturesClusterRole is the chart's ClusterRole holding exactly the write and read verbs of the
	// fixture kinds. The sandbox's fixture ServiceAccount is bound to it in the sandbox only.
	fixturesClusterRole = "kubemoot-fitness-fixtures"
	fixtureAccountName  = "fitness-fixtures"
	// defaultSandboxReadRole is the ClusterRole the crew's accounts get in the sandbox unless the suite
	// names another.
	defaultSandboxReadRole = "view"
	readBindingName        = "fitness-sandbox-read"
	// fixtureTokenSeconds is the life of the fixture identity's token, asked for again on every pass.
	fixtureTokenSeconds = 600

	sandboxQuotaName = "fitness-sandbox"
	sandboxPolicy    = "fitness-sandbox-isolation"
	sandboxMaxPods   = "20"
	sandboxMaxSvcs   = "10"
	// sandboxPodSecurity is the Pod Security level the sandbox enforces, so a fixture cannot be a
	// privileged pod or mount the node.
	sandboxPodSecurity = "baseline"
)

// trialLabel is the CrewFitness name as a label value and a namespace name carry it: lower case, dots as
// hyphens (a CrewFitness name may hold dots, a namespace name may not), at most maxSandboxLabelName
// characters, and ending in a letter or digit.
func trialLabel(name string) string {
	name = strings.ToLower(strings.ReplaceAll(name, ".", "-"))
	if len(name) > maxSandboxLabelName {
		name = name[:maxSandboxLabelName]
	}
	return strings.TrimRight(name, "-")
}

// sandboxName is the namespace of a trial: its CrewFitness's name, shortened to fit, and a short hash of
// the namespace and name so two Moots' trials, or two names that shorten alike, never share a sandbox.
func sandboxName(cf *kubemootv1alpha1.CrewFitness) string {
	sum := sha256.Sum256([]byte(cf.Namespace + "/" + cf.Name))
	return "fx-" + trialLabel(cf.Name) + "-" + hex.EncodeToString(sum[:3])
}

// isSandboxOf reports whether the namespace is the fitness sandbox made for the trial of that namespace
// and name (whatever incarnation of it): it carries the sandbox label and the trial's labels and has the
// name the trial's sandbox has.
func isSandboxOf(ns *corev1.Namespace, cf *kubemootv1alpha1.CrewFitness) bool {
	return ns.Labels[labelFitnessSandbox] == valueTrue && ns.Name == sandboxName(cf) &&
		ns.Labels[labelFitnessTrial] == trialLabel(cf.Name) && ns.Labels[labelFitnessTrialNamespace] == cf.Namespace
}

// withSandbox tells the runner the sandbox namespace, where the scenario's question and judge
// reference name it.
func withSandbox(spec *corev1.PodSpec, sandbox string) {
	if sandbox == "" {
		return
	}
	for i := range spec.Containers {
		if spec.Containers[i].Name == componentFitnessRunner {
			spec.Containers[i].Env = append(spec.Containers[i].Env, corev1.EnvVar{Name: envSandbox, Value: sandbox})
		}
	}
}

// setupGate brings the trial's situation into being before the runner starts. done is true when the
// caller must return res and err (the setup is still running or failed); false means there is no setup
// or it is ready and the Job may be created.
func (r *CrewFitnessReconciler) setupGate(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, content string) (done bool, res ctrl.Result, err error) {
	ft := fitnessscript.ParseFitnessTest(content)
	if ft.SetupErr != nil {
		res, err = r.setError(ctx, cf, "the scenario's setup is refused: "+ft.SetupErr.Error())
		return true, res, err
	}
	if len(ft.Setup) == 0 || (cf.Status.Setup != nil && cf.Status.Setup.Phase == kubemootv1alpha1.CrewFitnessSetupReady) {
		return false, ctrl.Result{}, nil
	}
	return r.advanceSetup(ctx, cf, ft.Setup)
}

// advanceSetup carries the setup as far as the cluster's state lets it go in one pass.
func (r *CrewFitnessReconciler) advanceSetup(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, ops []fitnessscript.SetupOp) (bool, ctrl.Result, error) {
	if err := addFinalizer(ctx, r.Client, cf, crewFitnessSandboxFinalizer); err != nil {
		return true, ctrl.Result{}, err
	}
	sandbox := sandboxName(cf)
	if cf.Status.Setup == nil {
		cf.Status.Setup = &kubemootv1alpha1.CrewFitnessSetup{
			Phase: kubemootv1alpha1.CrewFitnessSetupRunning, Sandbox: sandbox, Operations: int32(len(ops)),
		}
	}
	st := cf.Status.Setup
	if int(st.Operations) != len(ops) {
		return r.recordSetup(ctx, cf, setupProgress{fail: fmt.Sprintf(
			"the scenario's setup changed while the trial ran: it had %d operations and now has %d", st.Operations, len(ops))})
	}
	now := time.Now()
	ready, p, err := r.ensureSandbox(ctx, cf, sandbox, now)
	var refused *readRoleError
	if errors.As(err, &refused) {
		return r.recordSetup(ctx, cf, setupProgress{fail: refused.msg})
	}
	if err != nil {
		return true, ctrl.Result{}, err
	}
	if ready {
		if p, err = r.runOps(ctx, cf, ops, sandbox, now); err != nil {
			return true, ctrl.Result{}, err
		}
	}
	return r.recordSetup(ctx, cf, p)
}

// recordSetup writes the pass's outcome to status and says what the caller does next.
func (r *CrewFitnessReconciler) recordSetup(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, p setupProgress) (bool, ctrl.Result, error) {
	st := cf.Status.Setup
	switch {
	case p.fail != "":
		st.Phase, st.Message = kubemootv1alpha1.CrewFitnessSetupFailed, p.fail
		res, err := r.setError(ctx, cf, "setup failed: "+p.fail)
		return true, res, err
	case p.ready:
		st.Phase, st.Message, st.WaitingSince = kubemootv1alpha1.CrewFitnessSetupReady, "", nil
		return false, ctrl.Result{}, r.Status().Update(ctx, cf)
	}
	if p.message != "" {
		st.Message = p.message
	}
	return true, ctrl.Result{RequeueAfter: setupPollInterval}, r.Status().Update(ctx, cf)
}

// setupProgress is how far one pass got: ready when every operation is done, fail with the cause when
// the trial cannot have its situation, else it is waiting on the state of the cluster.
type setupProgress struct {
	ready   bool
	fail    string
	message string
}

func (p setupProgress) stops() bool { return p.ready || p.fail != "" || p.message != "" }

// runOps performs the operations in order from the first not done: an apply is done once its objects
// are applied, a wait once its condition is seen. It stops at the first wait whose condition is not
// there yet. Each finished operation is written to status before the next begins, so a lost update
// repeats only the operation it followed (an apply again changes nothing) and never an earlier one,
// which would undo a later step's change.
func (r *CrewFitnessReconciler) runOps(ctx context.Context, cf *kubemootv1alpha1.CrewFitness,
	ops []fitnessscript.SetupOp, sandbox string, now time.Time) (setupProgress, error) {
	st := cf.Status.Setup
	if int(st.Done) >= len(ops) {
		return setupProgress{ready: true}, nil
	}
	fc, err := r.fixtureClient(ctx, sandbox)
	if err != nil {
		return setupProgress{}, err
	}
	for int(st.Done) < len(ops) {
		op := ops[st.Done]
		st.Step = op.Step
		var p setupProgress
		if op.Kind == fitnessscript.SetupApply {
			p, err = r.runApply(ctx, fc, st, op, sandbox, now)
		} else {
			p, err = r.runWait(ctx, fc, st, op, sandbox, now)
		}
		if err != nil || p.stops() {
			return p, err
		}
		st.Done++
		st.WaitingSince = nil
		if int(st.Done) < len(ops) {
			if err := r.Status().Update(ctx, cf); err != nil {
				return p, err
			}
			st = cf.Status.Setup // the update replaced the status with the server's copy
		}
	}
	return setupProgress{ready: true}, nil
}

// runApply applies every manifest of the operation to the sandbox as the fixture identity. A refusal
// of the scenario's making fails the trial. A refusal of the identity's RBAC (its binding is not in
// effect yet) is waited out under the safety timeout.
func (r *CrewFitnessReconciler) runApply(ctx context.Context, fc client.Client, st *kubemootv1alpha1.CrewFitnessSetup,
	op fitnessscript.SetupOp, sandbox string, now time.Time) (setupProgress, error) {
	for _, m := range op.Manifests {
		err := applyFixture(ctx, fc, sandbox, m)
		switch {
		case err == nil:
		case permanentFixtureError(err):
			return setupProgress{fail: fmt.Sprintf("step %q: apply %s/%s: %v", op.Step, m.Kind, m.Name, err)}, nil
		case rbacFixtureError(err):
			return r.waitForIdentity(st, op, err, now), nil
		default:
			return setupProgress{}, err
		}
	}
	return setupProgress{}, nil
}

// waitForIdentity holds the setup while the fixture identity's binding takes effect, failing it only
// if the identity still may not apply after the safety timeout (the chart's ClusterRole is missing).
func (r *CrewFitnessReconciler) waitForIdentity(st *kubemootv1alpha1.CrewFitnessSetup, op fitnessscript.SetupOp,
	err error, now time.Time) setupProgress {
	if st.WaitingSince == nil {
		t := metav1.NewTime(now)
		st.WaitingSince = &t
	}
	if waitTimedOut(&st.WaitingSince.Time, now, fitnessscript.DefaultSetupTimeout) {
		return setupProgress{fail: fmt.Sprintf("step %q: the fixture identity may not apply fixtures after %s "+
			"(is the ClusterRole %s installed?): %v", op.Step, fitnessscript.DefaultSetupTimeout, fixturesClusterRole, err)}
	}
	return setupProgress{message: fmt.Sprintf("step %q: waiting for the fixture identity's binding to take effect", op.Step)}
}

// runWait looks once at the state the wait stands on.
func (r *CrewFitnessReconciler) runWait(ctx context.Context, fc client.Client, st *kubemootv1alpha1.CrewFitnessSetup,
	op fitnessscript.SetupOp, sandbox string, now time.Time) (setupProgress, error) {
	obs, err := observeWait(ctx, fc, sandbox, op.Wait)
	switch {
	case errors.Is(err, errFixtureRefused):
		return setupProgress{fail: fmt.Sprintf("step %q: %v", op.Step, err)}, nil
	case err != nil:
		return setupProgress{}, err
	case obs.satisfied():
		return setupProgress{}, nil
	}
	if st.WaitingSince == nil {
		t := metav1.NewTime(now)
		st.WaitingSince = &t
	}
	what := op.Describe()
	if waitTimedOut(&st.WaitingSince.Time, now, op.Wait.Timeout) {
		return setupProgress{fail: fmt.Sprintf("step %q: the condition never came: %s within %s; last seen: %s",
			op.Step, what, op.Wait.Timeout, obs.Seen)}, nil
	}
	return setupProgress{message: fmt.Sprintf("step %q: %s; seen: %s", op.Step, what, obs.Seen)}, nil
}

// reader reads through the API server when the reconciler has a reader that does, so a decision about
// a namespace never rests on a cache that has not seen it yet.
func (r *CrewFitnessReconciler) reader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// ensureSandbox makes sure the trial's namespace exists, labelled with the trial, with its quota and
// network policy. It returns ready when the namespace can take fixtures. Otherwise the progress says
// why: a failure when a namespace of that name is not this trial's sandbox (it is left alone) or the
// trial's own sandbox was deleted under it, and a wait, under the safety timeout, while an earlier
// incarnation's sandbox is still going away.
func (r *CrewFitnessReconciler) ensureSandbox(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, name string,
	now time.Time) (ready bool, p setupProgress, err error) {
	ns := &corev1.Namespace{}
	err = r.reader().Get(ctx, types.NamespacedName{Name: name}, ns)
	switch {
	case apierrors.IsNotFound(err):
		err = r.createSandbox(ctx, cf, name)
		return err == nil, setupProgress{}, err
	case err != nil:
		return false, p, err
	case !isSandboxOf(ns, cf):
		return false, setupProgress{fail: fmt.Sprintf(
			"namespace %q exists and is not a fitness sandbox of this trial; it is left alone", name)}, nil
	}
	own := ns.Labels[labelFitnessTrialUID] == string(cf.UID)
	switch {
	case !ns.DeletionTimestamp.IsZero() && own:
		return false, setupProgress{fail: "the trial's sandbox namespace was deleted while its setup ran"}, nil
	case !ns.DeletionTimestamp.IsZero():
		return false, r.waitForEarlierSandbox(cf.Status.Setup, now), nil
	case !own:
		// The sandbox of an earlier CrewFitness of this name: its fixtures are not this trial's.
		return false, setupProgress{}, client.IgnoreNotFound(r.Delete(ctx, ns))
	}
	if cf.Status.Setup.Done > 0 {
		return true, setupProgress{}, nil // the guards were made before the first operation finished
	}
	return true, setupProgress{}, r.ensureSandboxGuards(ctx, cf, name)
}

// waitForEarlierSandbox holds the setup while a sandbox of an earlier trial of this name terminates,
// failing it only if that does not end within the safety timeout.
func (r *CrewFitnessReconciler) waitForEarlierSandbox(st *kubemootv1alpha1.CrewFitnessSetup, now time.Time) setupProgress {
	if st.WaitingSince == nil {
		t := metav1.NewTime(now)
		st.WaitingSince = &t
	}
	if waitTimedOut(&st.WaitingSince.Time, now, fitnessscript.DefaultSetupTimeout) {
		return setupProgress{fail: "the sandbox of an earlier trial of this name did not finish terminating within " +
			fitnessscript.DefaultSetupTimeout.String()}
	}
	return setupProgress{message: "waiting for the sandbox of an earlier trial of this name to terminate"}
}

// createSandbox creates the namespace, labelled with the trial and enforcing the baseline Pod Security
// level, then its guards.
func (r *CrewFitnessReconciler) createSandbox(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, name string) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
		labelManagedBy:                       fitnessSandboxManagedBy,
		labelFitnessSandbox:                  valueTrue,
		labelFitnessTrial:                    trialLabel(cf.Name),
		labelFitnessTrialNamespace:           cf.Namespace,
		labelFitnessTrialUID:                 string(cf.UID),
		"pod-security.kubernetes.io/enforce": sandboxPodSecurity,
	}}}
	if err := r.Create(ctx, ns); client.IgnoreAlreadyExists(err) != nil {
		return err
	}
	logf.FromContext(ctx).Info("Created the trial's sandbox namespace", "sandbox", name, "crewfitness", cf.Name)
	return r.ensureSandboxGuards(ctx, cf, name)
}

// ensureSandboxGuards makes sure the sandbox holds its quota, which bounds what a fixture can start, and
// its network policy, which keeps a fixture's traffic inside the sandbox. It runs on every pass until
// the setup is ready, so a namespace the operator made and then crashed on is finished, not trusted.
func (r *CrewFitnessReconciler) ensureSandboxGuards(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, name string) error {
	quota := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: sandboxQuotaName, Namespace: name},
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
			corev1.ResourcePods:     resource.MustParse(sandboxMaxPods),
			corev1.ResourceServices: resource.MustParse(sandboxMaxSvcs),
		}},
	}
	if err := r.Create(ctx, quota); client.IgnoreAlreadyExists(err) != nil {
		return err
	}
	if err := r.Create(ctx, sandboxNetworkPolicy(name)); client.IgnoreAlreadyExists(err) != nil {
		return err
	}
	if err := r.ensureFixtureIdentity(ctx, name); err != nil {
		return err
	}
	return r.ensureReadBinding(ctx, cf, name)
}

// ensureFixtureIdentity makes the ServiceAccount fixtures are applied as, and binds it to the chart's
// fixtures ClusterRole in the sandbox only.
func (r *CrewFitnessReconciler) ensureFixtureIdentity(ctx context.Context, sandbox string) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: fixtureAccountName, Namespace: sandbox}}
	if err := r.Create(ctx, sa); client.IgnoreAlreadyExists(err) != nil {
		return err
	}
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: fixtureAccountName, Namespace: sandbox},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: fixtureAccountName, Namespace: sandbox}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: fixturesClusterRole},
	}
	return client.IgnoreAlreadyExists(r.Create(ctx, binding))
}

// ensureReadBinding lets the crew read the sandbox: its read ClusterRole, bound in the sandbox only, to
// the ServiceAccounts its agents and MCP servers run as. A crew that names none has nothing to bind.
func (r *CrewFitnessReconciler) ensureReadBinding(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, sandbox string) error {
	role := cf.Spec.SandboxReadRole
	if role == "" {
		role = defaultSandboxReadRole
	}
	if !r.sandboxReadRoleAllowed(role) {
		return &readRoleError{fmt.Sprintf("spec.sandboxReadRole %q is not a role this operator may bind in a sandbox "+
			"(allowed: %s; the chart's fitness.sandboxReadRoles adds more)", role, strings.Join(r.allowedReadRoles(), ", "))}
	}
	subjects, err := r.crewAccounts(ctx, cf.Namespace)
	if err != nil || len(subjects) == 0 {
		return err
	}
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: readBindingName, Namespace: sandbox},
		Subjects:   subjects,
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
	}
	if err := r.Create(ctx, binding); apierrors.IsForbidden(err) {
		return &readRoleError{fmt.Sprintf("the operator may not bind ClusterRole %q in the sandbox: %v "+
			"(is it listed in the chart's fitness.sandboxReadRoles?)", role, err)}
	} else if client.IgnoreAlreadyExists(err) != nil {
		return err
	}
	return nil
}

// readRoleError is a read-role refusal the scenario's suite caused, which a retry cannot fix: it fails the
// setup with the cause in status.setup.message.
type readRoleError struct{ msg string }

func (e *readRoleError) Error() string { return e.msg }

// allowedReadRoles are the roles spec.sandboxReadRole may name: the chart's list, and always the default.
func (r *CrewFitnessReconciler) allowedReadRoles() []string {
	return append([]string{defaultSandboxReadRole}, slices.DeleteFunc(slices.Clone(r.SandboxReadRoles),
		func(n string) bool { return n == defaultSandboxReadRole })...)
}

// sandboxReadRoleAllowed says whether the operator may bind the named ClusterRole in a sandbox.
func (r *CrewFitnessReconciler) sandboxReadRoleAllowed(role string) bool {
	return slices.Contains(r.allowedReadRoles(), role)
}

// crewAccounts are the ServiceAccounts the namespace's agents and MCP servers run as, each once.
func (r *CrewFitnessReconciler) crewAccounts(ctx context.Context, namespace string) ([]rbacv1.Subject, error) {
	agents := &kubemootv1alpha1.AgentList{}
	servers := &kubemootv1alpha1.MCPServerList{}
	if err := r.List(ctx, agents, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	if err := r.List(ctx, servers, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, a := range agents.Items {
		if a.Spec.Deployment != nil {
			names[a.Spec.Deployment.ServiceAccountName] = true
		}
	}
	for _, m := range servers.Items {
		names[m.Spec.ServiceAccountName] = true
	}
	delete(names, "")
	subjects := make([]rbacv1.Subject, 0, len(names))
	for n := range names {
		subjects = append(subjects, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: n, Namespace: namespace})
	}
	sort.Slice(subjects, func(i, j int) bool { return subjects[i].Name < subjects[j].Name })
	return subjects, nil
}

// fixtureClient is a client that acts as the sandbox's fixture identity, with a token asked for now.
func (r *CrewFitnessReconciler) fixtureClient(ctx context.Context, sandbox string) (client.Client, error) {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: fixtureAccountName, Namespace: sandbox}}
	req := &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(fixtureTokenSeconds))}}
	if err := r.SubResource("token").Create(ctx, sa, req); err != nil {
		return nil, fmt.Errorf("asking for the fixture identity's token: %w", err)
	}
	if r.FixtureClient != nil {
		return r.FixtureClient(ctx, req.Status.Token)
	}
	cfg := rest.AnonymousClientConfig(r.RESTConfig)
	cfg.BearerToken = req.Status.Token
	return client.New(cfg, client.Options{Scheme: r.Scheme})
}

// sandboxNetworkPolicy lets the sandbox's pods talk to each other and resolve names, and nothing else:
// no traffic in from, or out to, another namespace but DNS.
func sandboxNetworkPolicy(name string) *networkingv1.NetworkPolicy {
	dns := intstr.FromInt32(53)
	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: sandboxPolicy, Namespace: name},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}},
				{
					To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}},
					Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dns}, {Protocol: &tcp, Port: &dns}},
				},
			},
		},
	}
}

// releaseSandbox deletes the trial's sandbox when the trial ends or its CrewFitness is deleted, and lets
// go of the CrewFitness. It deletes only a namespace that is a sandbox of this trial; a namespace of the
// name that is something else is left alone. The namespace terminates on its own after the delete.
func (r *CrewFitnessReconciler) releaseSandbox(ctx context.Context, cf *kubemootv1alpha1.CrewFitness) error {
	if !controllerutil.ContainsFinalizer(cf, crewFitnessSandboxFinalizer) {
		return nil
	}
	ns := &corev1.Namespace{}
	err := r.reader().Get(ctx, types.NamespacedName{Name: sandboxName(cf)}, ns)
	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		return fmt.Errorf("reading the trial's sandbox: %w", err)
	case isSandboxOf(ns, cf) && ns.DeletionTimestamp.IsZero():
		if err := client.IgnoreNotFound(r.Delete(ctx, ns)); err != nil {
			return fmt.Errorf("deleting the trial's sandbox: %w", err)
		}
		logf.FromContext(ctx).Info("Deleted the trial's sandbox namespace", "sandbox", ns.Name, "crewfitness", cf.Name)
	}
	return removeFinalizer(ctx, r.Client, cf, crewFitnessSandboxFinalizer)
}
