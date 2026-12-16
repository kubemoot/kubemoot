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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/natspod"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// EnvMootStoreImage names the store image. An install that sets it runs a store for every Moot; one that does
// not runs none, and nothing is wired to one.
const EnvMootStoreImage = "KUBEMOOT_MOOT_STORE_IMAGE"

// Environment names of the install-wide settings every Moot's store is built from. The chart sets them
// from the mootStore values.
const (
	envStoreImage        = EnvMootStoreImage
	envStoreReplicas     = "KUBEMOOT_MOOT_STORE_REPLICAS"
	envStoreResources    = "KUBEMOOT_MOOT_STORE_RESOURCES"
	envStoreNodeSelector = "KUBEMOOT_MOOT_STORE_NODE_SELECTOR"
	envStoreTolerations  = "KUBEMOOT_MOOT_STORE_TOLERATIONS"
	// envStoreSettings is a JSON object of the store's own environment variables (MOOT_STORE_FACT_TTL and
	// the like), applied to every Moot's store.
	envStoreSettings = "KUBEMOOT_MOOT_STORE_SETTINGS"
	// envOperatorServiceAccount is the ServiceAccount the operator runs as, which every store lists as
	// its operator caller.
	envOperatorServiceAccount = "KUBEMOOT_OPERATOR_SERVICE_ACCOUNT"
)

const (
	storeContainer     = "moot-store"
	storeHashKeySecret = "moot-store-hash-key"
	storeHashKeyKey    = "hash-key"
	storeHashKeyVolume = "hash-key"
	storeCallersMap    = "moot-store-callers"
	storeCallersFile   = "callers.json"
	// storeCallersKey is the key of the callers document.
	storeCallersKey           = "callers"
	agentRuntimeComponentName = "agent-runtime"
	// authenticationGroup is the API group of TokenReview, and tokenReviewsResource its resource.
	authenticationGroup  = "authentication.k8s.io"
	tokenReviewsResource = "tokenreviews"
	// componentOperator is the operator in a store's callers.
	componentOperator = "operator"
	// defaultOperatorSA is the operator's ServiceAccount when the chart does not say.
	defaultOperatorSA = "kubemoot-operator"
	storePersonKeyMap = "kubemoot-person-key-public"
	// storePersonKeyDir is where the store reads the public half of its door's person key.
	storePersonKeyDir = "/etc/moot-store/person-keys"
	// storeAudience is the component label value of a store's pods.
	storeComponentLabel = netpol.ComponentMootStore
	// storeDoorServiceAccount is the Moot's door, a gateway caller of the store.
	storeDoorServiceAccount = mootDoorGatewayName

	reasonStoreReady        = "Ready"
	reasonStoreStarting     = "Starting"
	reasonStoreWaitingOnBus = "WaitingForBus"
	reasonStoreBackend      = "BackendNotDeployed"
	reasonStoreFailed       = "Failed"
	reasonStoreSharedSA     = "ServiceAccountShared"
)

// MootStoreConfig is what is the same for every Moot's store in the install: its image, replicas,
// resources, placement and the store's own settings. What is a Moot's own (whether it keeps data about
// people) comes from the Moot.
type MootStoreConfig struct {
	Image        string
	Replicas     int32
	Resources    corev1.ResourceRequirements
	NodeSelector map[string]string
	Tolerations  []corev1.Toleration
	// Settings are the store's environment variables, by name.
	Settings map[string]string
	// OperatorServiceAccount is the ServiceAccount the operator calls the store as.
	OperatorServiceAccount string
}

// MootStoreConfigFromEnv reads the install-wide store settings, or nil when the install names no store
// image (a status-only test): the Moot then runs no store.
func MootStoreConfigFromEnv(get func(string) string) (*MootStoreConfig, error) {
	image := get(envStoreImage)
	if image == "" {
		return nil, nil
	}
	cfg := &MootStoreConfig{Image: image, Replicas: 1, OperatorServiceAccount: get(envOperatorServiceAccount)}
	if cfg.OperatorServiceAccount == "" {
		cfg.OperatorServiceAccount = defaultOperatorSA
	}
	if v := get(envStoreReplicas); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("%s must be a positive number: %q", envStoreReplicas, v)
		}
		cfg.Replicas = int32(n)
	}
	for env, into := range map[string]any{
		envStoreResources: &cfg.Resources, envStoreNodeSelector: &cfg.NodeSelector,
		envStoreTolerations: &cfg.Tolerations, envStoreSettings: &cfg.Settings,
	} {
		if v := get(env); v != "" {
			if err := json.Unmarshal([]byte(v), into); err != nil {
				return nil, fmt.Errorf("%s: %w", env, err)
			}
		}
	}
	return cfg, nil
}

// storeCaller is one entry of a store's callers file (the moot-store's workload registry).
type storeCaller struct {
	Namespace      string `json:"namespace"`
	ServiceAccount string `json:"serviceAccount"`
	Component      string `json:"component"`
	Crew           string `json:"crew,omitempty"`
}

// crewAgentServiceAccount is the ServiceAccount a crew's agents run as unless an Agent names its own:
// one per crew, so the store can tell the crews apart.
func crewAgentServiceAccount(crew string) string { return identity.CrewAgentServiceAccount(crew) }

// storeCallers are the ServiceAccounts the Moot's store admits: its own door, the operator, and for
// each crew the ServiceAccounts its agents run as. A ServiceAccount two crews name is the first crew's
// (by name), and the others are returned so the Moot can say so.
func (r *MootReconciler) storeCallers(ctx context.Context, moot *kubemootv1alpha1.Moot) ([]storeCaller, []string, error) {
	crews := &kubemootv1alpha1.CrewList{}
	if err := r.List(ctx, crews, client.InNamespace(moot.Status.Namespace)); err != nil {
		return nil, nil, err
	}
	agents, err := liveAgents(ctx, r, client.InNamespace(moot.Status.Namespace))
	if err != nil {
		return nil, nil, err
	}
	callers := []storeCaller{
		{Namespace: moot.Status.Namespace, ServiceAccount: storeDoorServiceAccount, Component: "gateway"},
		{Namespace: operatorNamespace(), ServiceAccount: r.operatorServiceAccount(), Component: componentOperator},
	}
	names := make([]string, 0, len(crews.Items))
	for i := range crews.Items {
		names = append(names, crews.Items[i].Name)
	}
	sort.Strings(names)
	agentCallers, shared := agentRuntimeCallers(moot.Status.Namespace, names, explicitAgentAccounts(agents))
	return slices.Concat(callers, agentCallers), shared, nil
}

// explicitAgentAccounts are the ServiceAccounts Agents name for themselves, by crew.
func explicitAgentAccounts(agents []kubemootv1alpha1.Agent) map[string][]string {
	explicit := map[string][]string{}
	for i := range agents {
		a := &agents[i]
		if crew := a.Labels[labelCrew]; crew != "" && a.Spec.Deployment != nil && a.Spec.Deployment.ServiceAccountName != "" {
			explicit[crew] = append(explicit[crew], a.Spec.Deployment.ServiceAccountName)
		}
	}
	return explicit
}

// agentRuntimeCallers lists, for each crew in name order, the ServiceAccounts its agents run as. A crew's
// own ServiceAccount is reserved for it first, so an Agent that names another crew's account, or the
// door's, can claim neither: the claim is returned as shared and nothing is listed for it. Of an account
// two crews name, the first crew's has it and the other claim is returned as shared.
func agentRuntimeCallers(namespace string, crews []string, explicit map[string][]string) ([]storeCaller, []string) {
	taken := map[string]string{storeDoorServiceAccount: "the door"}
	for _, crew := range crews {
		taken[crewAgentServiceAccount(crew)] = crew
	}
	var callers []storeCaller
	var shared []string
	for _, crew := range crews {
		sas := slices.Compact(slices.Sorted(slices.Values(append([]string{crewAgentServiceAccount(crew)}, explicit[crew]...))))
		for _, sa := range sas {
			owner, claimed := taken[sa]
			switch {
			case !claimed:
				taken[sa] = crew
			case owner != crew:
				shared = append(shared, fmt.Sprintf("%s (crew %s, held by %s)", sa, crew, owner))
				continue
			}
			callers = append(callers, storeCaller{Namespace: namespace, ServiceAccount: sa, Component: agentRuntimeComponentName, Crew: crew})
		}
	}
	return callers, shared
}

func (r *MootReconciler) operatorServiceAccount() string {
	if r.Store != nil && r.Store.OperatorServiceAccount != "" {
		return r.Store.OperatorServiceAccount
	}
	return defaultOperatorSA
}

// storeLabels are the labels of the store's objects and the selector of its pods.
func storeLabels() map[string]string {
	return map[string]string{
		labelName: MootStoreName, labelInstance: mootInstanceLabel,
		labelManagedBy: managedByValue, labelComponent: storeComponentLabel,
	}
}

// storeRBACName is the cluster-scoped RBAC of a Moot's store: it may check callers' tokens and nothing else.
func storeRBACName(namespace string) string { return "moot-" + namespace + "-store" }

// reconcileStore runs the Moot's store: ServiceAccount (TokenReview only), callers, hash key, the NATS
// credential, Deployment and Service, and records the Store condition from the Deployment's readiness.
// It does nothing when the install names no store image.
func (r *MootReconciler) reconcileStore(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	if !mootKeepsStore(moot) {
		setMootCondition(moot, kubemootv1alpha1.MootConditionStore, metav1.ConditionFalse, reasonStoreBackend,
			"The store backend is not deployed by the operator; only nats is")
		return nil
	}
	if !secretExists(ctx, r.Client, MootStoreSecretName(moot.Status.Namespace), operatorNamespace()) {
		setMootCondition(moot, kubemootv1alpha1.MootConditionStore, metav1.ConditionFalse, reasonStoreWaitingOnBus,
			"The store's NATS credential is not minted yet")
		return nil
	}
	ready, shared, err := r.ensureStore(ctx, moot)
	switch {
	case err != nil:
		setMootCondition(moot, kubemootv1alpha1.MootConditionStore, metav1.ConditionFalse, reasonStoreFailed, err.Error())
		return err
	case len(shared) > 0:
		setMootCondition(moot, kubemootv1alpha1.MootConditionStore, metav1.ConditionFalse, reasonStoreSharedSA,
			"A ServiceAccount is named by two crews, so only the first has memory: "+strings.Join(shared, ", "))
	case !ready:
		setMootCondition(moot, kubemootv1alpha1.MootConditionStore, metav1.ConditionFalse, reasonStoreStarting,
			startingMessage(ctx, r.Client, "store", moot.Status.Namespace, storeLabels()))
	default:
		setMootCondition(moot, kubemootv1alpha1.MootConditionStore, metav1.ConditionTrue, reasonStoreReady, "The store serves the Moot's crews.")
	}
	return nil
}

func (r *MootReconciler) ensureStore(ctx context.Context, moot *kubemootv1alpha1.Moot) (bool, []string, error) {
	callers, shared, err := r.storeCallers(ctx, moot)
	if err != nil {
		return false, nil, err
	}
	steps := []func() error{
		func() error { return r.ensureStoreServiceAccount(ctx, moot) },
		func() error { return r.ensureStoreRBAC(ctx, moot) },
		func() error { return r.ensureHashKey(ctx, moot) },
		func() error {
			replicateSecret(ctx, r.Client, MootStoreSecretName(moot.Status.Namespace), moot.Status.Namespace)
			return nil
		},
		func() error { replicateNATSSecrets(ctx, r.Client, moot.Status.Namespace); return nil },
		func() error { return r.ensureStoreCallers(ctx, moot, callers) },
		func() error { return r.ensureStoreService(ctx, moot) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return false, nil, err
		}
	}
	dep, err := r.ensureStoreDeployment(ctx, moot, callers)
	if err != nil {
		return false, nil, err
	}
	return dep.Status.ReadyReplicas > 0, shared, nil
}

func (r *MootReconciler) ensureStoreServiceAccount(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: MootStoreName, Namespace: moot.Status.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = storeLabels()
		sa.AutomountServiceAccountToken = boolPtr(true)
		return controllerutil.SetControllerReference(moot, sa, r.Scheme)
	})
	return err
}

// ensureStoreRBAC gives the store's ServiceAccount the one right it needs: create TokenReviews.
func (r *MootReconciler) ensureStoreRBAC(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	name := storeRBACName(moot.Status.Namespace)
	cr := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, cr, func() error {
		cr.Labels = storeLabels()
		cr.Rules = []rbacv1.PolicyRule{{APIGroups: []string{authenticationGroup}, Resources: []string{tokenReviewsResource}, Verbs: []string{"create"}}}
		return nil
	}); err != nil {
		return err
	}
	crb := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, crb, func() error {
		crb.Labels = storeLabels()
		crb.RoleRef = rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: kindClusterRole, Name: name}
		crb.Subjects = []rbacv1.Subject{{Kind: "ServiceAccount", Name: MootStoreName, Namespace: moot.Status.Namespace}}
		return nil
	})
	return err
}

// ensureHashKey makes the Moot's pseudonym key once. It is never updated: rotating it ends every link
// between a person and what they produced. It has no owner, so deleting the Moot keeps it unless the
// Moot's store says not to retain.
func (r *MootReconciler) ensureHashKey(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	key := types.NamespacedName{Namespace: moot.Status.Namespace, Name: storeHashKeySecret}
	err := r.Get(ctx, key, &corev1.Secret{})
	if err == nil || !apierrors.IsNotFound(err) {
		return err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: storeLabels()},
		Data:       map[string][]byte{storeHashKeyKey: []byte(hex.EncodeToString(raw))},
	}
	if err := r.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

func (r *MootReconciler) ensureStoreCallers(ctx context.Context, moot *kubemootv1alpha1.Moot, callers []storeCaller) error {
	raw, err := storeCallersJSON(callers)
	if err != nil {
		return err
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: storeCallersMap, Namespace: moot.Status.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		cm.Labels = storeLabels()
		cm.Data = map[string]string{storeCallersFile: raw}
		return controllerutil.SetControllerReference(moot, cm, r.Scheme)
	})
	return err
}

func storeCallersJSON(callers []storeCaller) (string, error) {
	raw, err := json.MarshalIndent(map[string][]storeCaller{storeCallersKey: callers}, "", "  ")
	return string(raw), err
}

func (r *MootReconciler) ensureStoreService(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: MootStoreName, Namespace: moot.Status.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		svc.Labels = storeLabels()
		svc.Spec.Type = corev1.ServiceTypeClusterIP
		svc.Spec.Selector = storeLabels()
		svc.Spec.Ports = []corev1.ServicePort{{Name: portNameHTTP, Port: MootStorePort,
			TargetPort: intstr.FromString(portNameHTTP), Protocol: corev1.ProtocolTCP}}
		return controllerutil.SetControllerReference(moot, svc, r.Scheme)
	})
	return err
}

func (r *MootReconciler) ensureStoreDeployment(ctx context.Context, moot *kubemootv1alpha1.Moot,
	callers []storeCaller) (*appsv1.Deployment, error) {
	raw, err := storeCallersJSON(callers)
	if err != nil {
		return nil, err
	}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: MootStoreName, Namespace: moot.Status.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, dep, func() error {
		dep.Labels = storeLabels()
		dep.Spec = r.storeDeploymentSpec(moot, raw)
		return controllerutil.SetControllerReference(moot, dep, r.Scheme)
	})
	return dep, err
}

// storeDeploymentSpec is the store's pod: a non-root, read-only service that keeps nothing on disk (the
// durable data is in the Moot's NATS account).
func (r *MootReconciler) storeDeploymentSpec(moot *kubemootv1alpha1.Moot, callersJSON string) appsv1.DeploymentSpec {
	cfg := r.Store
	sum := sha256.Sum256([]byte(callersJSON))
	labels := storeLabels()
	mode := int32(0o440)
	spec := corev1.PodSpec{
		ServiceAccountName: MootStoreName,
		ImagePullSecrets:   r.ConfigCache.GetImagePullSecrets(),
		NodeSelector:       cfg.NodeSelector,
		Tolerations:        cfg.Tolerations,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot: boolPtr(true), RunAsUser: int64Ptr(65532), RunAsGroup: int64Ptr(65532),
			// The mounted key Secrets (0440) are owned by this group, so the non-root store can read them.
			FSGroup:        int64Ptr(65532),
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name: storeContainer, Image: cfg.Image, ImagePullPolicy: corev1.PullIfNotPresent,
			Ports:         []corev1.ContainerPort{{Name: portNameHTTP, ContainerPort: MootStorePort, Protocol: corev1.ProtocolTCP}},
			Env:           r.storeEnv(moot),
			Resources:     cfg.Resources,
			StartupProbe:  &corev1.Probe{ProbeHandler: httpProbe("/healthz"), PeriodSeconds: 2, FailureThreshold: 30},
			LivenessProbe: &corev1.Probe{ProbeHandler: httpProbe("/healthz"), PeriodSeconds: 10, FailureThreshold: 3},
			// Not ready while the backend is unreachable: callers fail closed.
			ReadinessProbe: &corev1.Probe{ProbeHandler: httpProbe("/readyz"), PeriodSeconds: 5, FailureThreshold: 2},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: boolPtr(false), ReadOnlyRootFilesystem: boolPtr(true),
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{dropAllCapability}},
			},
			VolumeMounts: []corev1.VolumeMount{
				{Name: "callers", MountPath: "/etc/moot-store/callers.json", SubPath: storeCallersFile, ReadOnly: true},
				{Name: storeHashKeyVolume, MountPath: "/etc/moot-store/hash-key", SubPath: storeHashKeyKey, ReadOnly: true},
				{Name: "person-keys", MountPath: storePersonKeyDir, ReadOnly: true},
			},
		}},
		Volumes: []corev1.Volume{
			{Name: "callers", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: storeCallersMap}}}},
			{Name: storeHashKeyVolume, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
				SecretName: storeHashKeySecret, DefaultMode: &mode}}},
			// Optional: the public key is published when the Moot's door is built, which may come after the
			// store starts. The store follows the file and refuses person scope until it has a key.
			{Name: "person-keys", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: storePersonKeyMap}, Optional: boolPtr(true)}}},
		},
	}
	natspod.FromEnv().ApplyCreds(&spec, MootStoreSecretName(moot.Status.Namespace), mesh.MootStoreInboxPrefix, storeContainer)
	replicas := cfg.Replicas
	return appsv1.DeploymentSpec{
		Replicas: &replicas,
		Selector: &metav1.LabelSelector{MatchLabels: labels},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{
				// A change to the callers restarts the pods that read the file at start.
				"kubemoot.ai/callers-checksum": hex.EncodeToString(sum[:8]),
			}},
			Spec: spec,
		},
	}
}

func httpProbe(path string) corev1.ProbeHandler {
	return corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString(portNameHTTP)}}
}

// storeEnv is the store's environment: the install-wide settings, then the Moot's own.
func (r *MootReconciler) storeEnv(moot *kubemootv1alpha1.Moot) []corev1.EnvVar {
	own := map[string]string{
		envNATSURL:             os.Getenv(envNATSURL),
		"MOOT_STORE_BACKEND":   string(kubemootv1alpha1.MootStoreBackendNATS),
		"MOOT_STORE_NAMESPACE": moot.Status.Namespace,
		"MOOT_STORE_PEOPLE":    strconv.FormatBool(mootKeepsPeople(moot)),
	}
	merged := map[string]string{}
	for k, v := range r.Store.Settings {
		merged[k] = v
	}
	for k, v := range own { // the Moot's own values win over an install-wide setting of the same name
		merged[k] = v
	}
	names := make([]string, 0, len(merged))
	for k := range merged {
		names = append(names, k)
	}
	sort.Strings(names)
	env := make([]corev1.EnvVar, 0, len(names))
	for _, k := range names {
		env = append(env, corev1.EnvVar{Name: k, Value: merged[k]})
	}
	return env
}

// mootKeepsPeople reports whether the Moot keeps data about people: off unless the Moot turns it on.
func mootKeepsPeople(moot *kubemootv1alpha1.Moot) bool {
	m := moot.Spec.Memory
	return m != nil && m.PersonScope != nil && m.PersonScope.Enabled
}

// removeStore removes what the store left that no owner reference collects: its cluster RBAC, its
// NATS credential's copy and the hash key.
func (r *MootReconciler) removeStore(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	name := storeRBACName(moot.Status.Namespace)
	r.doors().deleteClusterRBACNamed(ctx, name)
	// Deleting a Moot deletes its data: the hash key goes with the rest, whether or not the namespace is
	// deleted after it (a protected namespace is kept).
	objs := []client.Object{
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: MootStoreSecretName(moot.Status.Namespace), Namespace: moot.Status.Namespace}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: storeHashKeySecret, Namespace: moot.Status.Namespace}},
	}
	for _, o := range objs {
		if err := r.Delete(ctx, o); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("remove the store's %s: %w", o.GetName(), err)
		}
	}
	return nil
}
