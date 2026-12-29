/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/internal/gomem"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	meshcontract "github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const maxReportTrials = 20

const mcpServerFinalizer = "kubemoot.ai/mcpserver-finalizer"

// MCPServerReconciler reconciles a MCPServer object
type MCPServerReconciler struct {
	// Recorder puts a Warning on the owner when a RAGSource of the name its generated one uses was not made
	// by the operator. Nil emits none.
	Recorder events.EventRecorder
	client.Client
	Scheme        *runtime.Scheme
	ConfigCache   *ConfigCache
	NATSPublisher *kubemootnats.Publisher
	// NetPol applies the network policies generated for the server. Nil generates none.
	NetPol *NetPolicySync
	// ToolAuthz says where a calling server reaches its gateway.
	ToolAuthz *ToolAuthz
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=mcpservers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mcpservers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mcpservers/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mcpserverreports,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mcpserverreports/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=node.k8s.io,resources=runtimeclasses,verbs=get;list;watch

// Reconcile handles MCPServer reconciliation
func (r *MCPServerReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the MCPServer instance
	mcpServer := &kubemootv1alpha1.MCPServer{}
	if err := r.Get(ctx, req.NamespacedName, mcpServer); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Handle deletion
	if !mcpServer.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, mcpServer)
	}

	// Add finalizer if not present
	if added, result, err := r.ensureFinalizer(ctx, mcpServer); added || err != nil {
		return result, err
	}

	// A server that no longer has a tool index loses the RAGSource the operator made for it.
	r.retireStaleToolIndex(ctx, mcpServer)

	// Check if this is an external MCP server (no deployment needed)
	if mcpServer.Spec.ExternalEndpoint != "" {
		log.Info("Reconciling external MCPServer", "name", mcpServer.Name, "endpoint", mcpServer.Spec.ExternalEndpoint)
		clearImageResolution(mcpServer)
		if err := r.NetPol.Apply(ctx, mcpServer, mcpServer.Namespace, nil); err != nil {
			return ctrl.Result{}, err
		}
		meta.RemoveStatusCondition(&mcpServer.Status.Conditions, netpol.ConditionEgressEnforced)
		meta.RemoveStatusCondition(&mcpServer.Status.Conditions, ConditionRuntimeClassAvailable)
		return r.reconcileExternalMCPServer(ctx, mcpServer)
	}

	return r.reconcileManagedMCPServer(ctx, mcpServer)
}

// reconcileManagedMCPServer reconciles an image-backed MCPServer: resolves its image,
// then its Deployment and Service, and reports status.
func (r *MCPServerReconciler) reconcileManagedMCPServer(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	setDeprecatedNamesCondition(mcpServer)

	// Resolve the image: spec.image, or the KubemootConfig image spec.kubemootImage selects
	res, err := r.resolveMCPServerImage(ctx, mcpServer)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !res.ok() {
		return r.reconcileUnresolvedImage(ctx, mcpServer, res)
	}
	setImageResolvedCondition(mcpServer, res)

	// A RuntimeClass the pods ask for that does not exist holds the Deployment; the
	// RuntimeClass watch re-reconciles when it appears. The sync writes the status, and the
	// response resets the object's spec, so it runs on the object the user owns, before the
	// copy that carries the resolved image is made.
	if err := syncRuntimeClassConditionFor(ctx, r.Client, mcpServer, &mcpServer.Status.Conditions, mcpRuntimeClassName(mcpServer)); err != nil {
		return ctrl.Result{}, err
	}
	mcpServer = withQueryWorkspace(withQueryEngineEnv(withResolvedImage(mcpServer, res.Image), res.QueryEngine), res.QueryEngine)
	if mcpServer, err = r.withResolvedAccess(ctx, mcpServer); err != nil {
		return ctrl.Result{}, err
	}

	log.Info("Reconciling managed MCPServer", "name", mcpServer.Name, "image", res.Image)

	if msg, held := runtimeClassHold(mcpServer.Status.Conditions); held {
		return r.updateStatus(ctx, mcpServer, phasePending, false, msg,
			withEndpoint(buildMCPServerEndpoint(mcpServer)),
			withImage(mcpServer.Spec.Image),
			withCapabilities(mcpServer.Spec.Capabilities))
	}

	// Reconcile Deployment
	deployment, err := r.reconcileGuardedDeployment(ctx, mcpServer)
	if err != nil {
		return r.updateStatus(ctx, mcpServer, "Error", false, fmt.Sprintf("Failed to reconcile deployment: %v", err))
	}

	// Reconcile Service
	// For http/sse transport: always create service on configured port
	// For stdio transport: create service if proxy injection is enabled (proxy exposes HTTP)
	if shouldCreateMCPServerService(mcpServer) {
		if _, err := r.reconcileService(ctx, mcpServer); err != nil {
			return r.updateStatus(ctx, mcpServer, "Error", false, fmt.Sprintf("Failed to reconcile service: %v", err))
		}
	}

	if err := r.reconcileNetworkPoliciesAt(ctx, mcpServer, false); err != nil {
		return r.updateStatus(ctx, mcpServer, "Error", false, fmt.Sprintf("Failed to reconcile network policies: %v", err))
	}

	// Update status based on deployment state
	return r.updateStatusFromDeployment(ctx, mcpServer, deployment)
}

// ensureFinalizer adds the MCPServer finalizer if missing. It returns added=true
// (with a requeue Result) when it added the finalizer, signalling the caller to
// stop and let the update re-trigger reconciliation.
func (r *MCPServerReconciler) ensureFinalizer(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (bool, ctrl.Result, error) {
	if controllerutil.ContainsFinalizer(mcpServer, mcpServerFinalizer) {
		return false, ctrl.Result{}, nil
	}
	if err := addFinalizer(ctx, r.Client, mcpServer, mcpServerFinalizer); err != nil {
		return false, ctrl.Result{}, err
	}
	return true, requeueNow(), nil
}

// shouldCreateMCPServerService reports whether a Service should be created.
// For http/sse transport a Service is always created; for stdio transport one is
// created only when proxy injection is enabled (default: true).
func shouldCreateMCPServerService(mcpServer *kubemootv1alpha1.MCPServer) bool {
	if mcpServer.Spec.Transport != kubemootv1alpha1.TransportStdio {
		return true
	}
	return mcpServerProxyEnabled(mcpServer)
}

// mcpServerProxyEnabled reports whether proxy injection is enabled for the
// MCPServer (default: true when unspecified).
func mcpServerProxyEnabled(mcpServer *kubemootv1alpha1.MCPServer) bool {
	return mcpServer.Spec.ProxyInjection == nil || kubemootv1alpha1.BoolOrTrue(mcpServer.Spec.ProxyInjection.Enabled)
}

// mcpServerProxyPort returns the bridge/proxy port for the MCPServer, defaulting
// to 8080 when not explicitly configured.
func mcpServerProxyPort(mcpServer *kubemootv1alpha1.MCPServer) int32 {
	if mcpServer.Spec.ProxyInjection != nil && mcpServer.Spec.ProxyInjection.Port > 0 {
		return mcpServer.Spec.ProxyInjection.Port
	}
	return int32(8080)
}

// mcpServerServicePort is the port the server's Service exposes: the bridge port for a
// stdio server with proxy injection, else spec.port (3000 when unset).
func mcpServerServicePort(mcpServer *kubemootv1alpha1.MCPServer) int32 {
	if mcpServer.Spec.Transport == kubemootv1alpha1.TransportStdio && mcpServerProxyEnabled(mcpServer) {
		return mcpServerProxyPort(mcpServer)
	}
	if mcpServer.Spec.Port != 0 {
		return mcpServer.Spec.Port
	}
	return defaultMCPServerPort
}

// mcpServerPodLabels are the labels on the server's pods and the Service selector.
func mcpServerPodLabels(mcpServer *kubemootv1alpha1.MCPServer) map[string]string {
	return map[string]string{
		labelName:      boundedName(mcpServer.Name),
		labelInstance:  boundedName(mcpServer.Name),
		labelManagedBy: managedByValue,
		labelComponent: componentMCPServer,
	}
}

// reconcileExternalMCPServer handles external MCP servers (no deployment needed)
func (r *MCPServerReconciler) reconcileExternalMCPServer(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (ctrl.Result, error) {
	// External MCP servers don't need deployment or service
	// Just set the status with the external endpoint
	if err := r.checkCredential(ctx, mcpServer); err != nil {
		return r.updateStatus(ctx, mcpServer, phaseError, false, err.Error(),
			withEndpoint(mcpServer.Spec.ExternalEndpoint),
			withCapabilities(mcpServer.Spec.Capabilities))
	}
	return r.updateStatus(ctx, mcpServer, phaseReady, true, "External MCP server",
		withEndpoint(mcpServer.Spec.ExternalEndpoint),
		withCapabilities(mcpServer.Spec.Capabilities))
}

// reconcileDeployment creates or updates the MCP server Deployment
func (r *MCPServerReconciler) reconcileDeployment(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (*appsv1.Deployment, error) {
	deployment := &appsv1.Deployment{}
	deploymentName := types.NamespacedName{
		Name:      boundedName(mcpServer.Name),
		Namespace: mcpServer.Namespace,
	}

	err := r.Get(ctx, deploymentName, deployment)
	if err != nil && !errors.IsNotFound(err) {
		return nil, err
	}

	if err := r.ensureCallerAccount(ctx, mcpServer); err != nil {
		return nil, fmt.Errorf("the account the server calls its gateway with: %w", err)
	}

	keys, keyErr := r.ensureChannelKeys(ctx, mcpServer)
	if keyErr != nil {
		return nil, keyErr
	}

	// Build desired deployment
	desiredDeployment := r.buildDeployment(mcpServer)
	setChannelKeysHash(desiredDeployment, keys)

	if errors.IsNotFound(err) {
		return r.createDeployment(ctx, mcpServer, desiredDeployment)
	}

	// Update existing deployment only if spec changed (using hash annotation)
	return r.updateDeploymentIfChanged(ctx, mcpServer, deployment, desiredDeployment)
}

// createDeployment sets the owner reference and hash annotation on the desired
// deployment and creates it.
func (r *MCPServerReconciler) createDeployment(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, desiredDeployment *appsv1.Deployment) (*appsv1.Deployment, error) {
	log := logf.FromContext(ctx)

	log.Info("Creating Deployment", "name", mcpServer.Name)
	if err := controllerutil.SetControllerReference(mcpServer, desiredDeployment, r.Scheme); err != nil {
		return nil, err
	}
	setDeploymentHash(desiredDeployment, computeDeploymentHash(desiredDeployment))
	if err := r.Create(ctx, desiredDeployment); err != nil {
		return nil, err
	}
	return desiredDeployment, nil
}

// updateDeploymentIfChanged updates the existing deployment only when its spec
// hash differs from the desired one (or when it lacks a hash annotation).
func (r *MCPServerReconciler) updateDeploymentIfChanged(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, deployment, desiredDeployment *appsv1.Deployment) (*appsv1.Deployment, error) {
	log := logf.FromContext(ctx)

	desiredHash := computeDeploymentHash(desiredDeployment)
	currentHash := deployment.Annotations[deploymentHashAnnotation]

	if currentHash == "" {
		// Deployment exists but has no hash annotation (created before this fix or by another controller)
		// Just add the annotation without changing spec to avoid unnecessary ReplicaSet creation
		log.Info("Adding hash annotation to existing Deployment", "name", mcpServer.Name)
		setDeploymentHash(deployment, desiredHash)
		if err := r.Update(ctx, deployment); err != nil {
			return nil, err
		}
	} else if currentHash != desiredHash {
		log.Info("Updating Deployment", "name", mcpServer.Name, "reason", "spec changed")
		deployment.Spec = desiredDeployment.Spec
		setDeploymentHash(deployment, desiredHash)
		if err := r.Update(ctx, deployment); err != nil {
			return nil, err
		}
	}

	return deployment, nil
}

// setDeploymentHash sets the deployment hash annotation, initializing the
// annotations map when needed.
func setDeploymentHash(deployment *appsv1.Deployment, hash string) {
	if deployment.Annotations == nil {
		deployment.Annotations = make(map[string]string)
	}
	deployment.Annotations[deploymentHashAnnotation] = hash
}

// buildDeployment creates the Deployment spec for the MCP server. It reads the NATS annotations only: a
// server that declares none gets its access from withNATSAccess, which the reconcile runs first.
func (r *MCPServerReconciler) buildDeployment(mcpServer *kubemootv1alpha1.MCPServer) *appsv1.Deployment {
	replicas := int32(2)
	if mcpServer.Spec.Replicas != nil {
		replicas = *mcpServer.Spec.Replicas
	}

	port := int32(3000)
	if mcpServer.Spec.Port != 0 {
		port = mcpServer.Spec.Port
	}

	labels := mcpServerPodLabels(mcpServer)

	container := buildMCPServerContainer(mcpServer, port)
	strictSecurity := mcpServer.Spec.SecurityMode == kubemootv1alpha1.SecurityModeStrict
	seccompProfile := applyMCPServerSecurityContext(&container, strictSecurity)
	container.SecurityContext = overlaySecurityContext(container.SecurityContext, mcpServer.Spec.SecurityContext)

	volumes, volumeMounts := buildMCPServerVolumes(mcpServer)
	container.VolumeMounts = volumeMounts

	initContainers, volumes, container := r.applyBridgeSidecar(mcpServer, container, volumes, volumeMounts)
	// User-declared sidecars (e.g. the workspace-access materializer) run as native
	// sidecars alongside the bridge, sharing the pod's volumes.
	initContainers = append(initContainers, buildUserSidecars(mcpServer)...)

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      boundedName(mcpServer.Name),
			Namespace: mcpServer.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					InitContainers:                initContainers,
					Containers:                    []corev1.Container{container},
					Volumes:                       volumes,
					TerminationGracePeriodSeconds: int64Ptr(30),
					ServiceAccountName:            mcpServer.Spec.ServiceAccountName,
					RuntimeClassName:              runtimeClassPtr(mcpRuntimeClassName(mcpServer)),
					AutomountServiceAccountToken:  automountTokenFor(mcpServer.Spec.ServiceAccountName),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot:   boolPtr(strictSecurity),
						SeccompProfile: &seccompProfile,
					},
					ImagePullSecrets: r.ConfigCache.GetImagePullSecrets(),
				},
			},
		},
	}

	if mcpServer.Annotations[AnnotationNATSConnection] == natsClusterProfile &&
		mcpServer.Namespace == OperatorNamespace() {
		spec := &deployment.Spec.Template.Spec
		applyBusCreds(spec, ClusterSecretName(natsClusterProfile), meshcontract.ClusterInboxPrefix(natsClusterProfile),
			natsContainersOf(mcpServer, spec)...)
	} else if profile, crew, ok := natsAccessOf(mcpServer, nil); ok {
		spec := &deployment.Spec.Template.Spec
		applyBusCreds(spec, busacct.SecretName(busacct.ClassMCP, mcpServer.Name),
			crewIdentity(mcpServer.Namespace, crew).InboxPrefix(profile), natsContainersOf(mcpServer, spec)...)
	}
	applyGatewayCaller(mcpServer, deployment)
	// Last, so that nothing given to the server's containers, a bus credential included, reaches the runner.
	applyIsolatedExecution(mcpServer, &deployment.Spec.Template.Spec)
	return deployment
}

// mcpRuntimeClassName is the RuntimeClass an MCPServer's pod asks for; empty means none.
func mcpRuntimeClassName(mcpServer *kubemootv1alpha1.MCPServer) string {
	if mcpServer.Spec.RuntimeClassName == nil {
		return ""
	}
	return *mcpServer.Spec.RuntimeClassName
}

// runtimeClassRequests maps a changed RuntimeClass to the MCP servers whose pods ask for it.
func (r *MCPServerReconciler) runtimeClassRequests(ctx context.Context, obj client.Object) []reconcile.Request {
	return runtimeClassRequestsFor(ctx, r.Client, obj, &kubemootv1alpha1.MCPServerList{}, func(o client.Object) string {
		mcpServer, _ := o.(*kubemootv1alpha1.MCPServer)
		return mcpRuntimeClassName(mcpServer)
	})
}

// emptyDirVolumeName is the deterministic pod-volume name for the i-th
// EmptyDirVolume. Shared by buildMCPServerVolumes and buildUserSidecars so the
// name is defined in one place.
func emptyDirVolumeName(i int) string {
	return fmt.Sprintf("empty-vol-%d", i)
}

// buildUserSidecars renders MCPServer.Spec.Sidecars as modern native sidecars
// (initContainers with restartPolicy=Always). The operator forces RestartPolicy
// regardless of what the caller set, so a supplied container reliably runs for
// the pod's lifetime alongside the main container instead of blocking startup.
// Each sidecar also gets the pod's EmptyDirVolumes mounted at the same paths the
// main container sees (EmptyDirVolume has no user-settable name, so the sidecar
// cannot reference it itself) - this is how a sidecar stages files the main
// container reads (the workspace-access materializer -> the code sandbox).
func buildUserSidecars(mcpServer *kubemootv1alpha1.MCPServer) []corev1.Container {
	if len(mcpServer.Spec.Sidecars) == 0 {
		return nil
	}
	emptyDirMounts := emptyDirVolumeMounts(mcpServer)
	restartAlways := corev1.ContainerRestartPolicyAlways
	sidecars := make([]corev1.Container, 0, len(mcpServer.Spec.Sidecars))
	for i := range mcpServer.Spec.Sidecars {
		sc := *mcpServer.Spec.Sidecars[i].DeepCopy()
		sc.RestartPolicy = &restartAlways
		sc.VolumeMounts = appendFreeMounts(sc.VolumeMounts, emptyDirMounts)
		sc.Env = withNamespaceEnv(sc.Env)
		sidecars = append(sidecars, sc)
	}
	return sidecars
}

// defaultBridgeResources is the mcp-bridge sidecar's size: it uses about 3MiB at rest and 16MiB at
// most, so the 64Mi limit is four times the largest use seen.
func defaultBridgeResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("10m"),
			corev1.ResourceMemory: resource.MustParse("16Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("64Mi"),
		},
	}
}

// withNamespaceEnv returns a copy of env with KUBEMOOT_NAMESPACE from the
// downward API appended, unless env already sets it. MCP servers that build
// namespaced subjects or keys (scheduling-mcp, workspace-access) read it.
func withNamespaceEnv(env []corev1.EnvVar) []corev1.EnvVar {
	for _, e := range env {
		if e.Name == crewscope.NamespaceEnv {
			return env
		}
	}
	out := make([]corev1.EnvVar, 0, len(env)+1)
	out = append(out, env...)
	return append(out, namespaceEnvVar())
}

// buildMCPServerContainer creates the main container spec for an MCP server.
func buildMCPServerContainer(mcpServer *kubemootv1alpha1.MCPServer, port int32) corev1.Container {
	container := corev1.Container{
		Name:            componentMCPServer,
		Image:           mcpServer.Spec.Image,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Ports: []corev1.ContainerPort{
			{
				Name:          "mcp",
				ContainerPort: port,
				Protocol:      corev1.ProtocolTCP,
			},
		},
		Env: withNamespaceEnv(mcpServer.Spec.Env),
	}

	if len(mcpServer.Spec.Command) > 0 {
		container.Command = mcpServer.Spec.Command
	}
	if len(mcpServer.Spec.Args) > 0 {
		container.Args = mcpServer.Spec.Args
	}

	if mcpServer.Spec.SecretRef != "" {
		container.EnvFrom = []corev1.EnvFromSource{
			{
				SecretRef: &corev1.SecretEnvSource{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: mcpServer.Spec.SecretRef,
					},
				},
			},
		}
	}

	if mcpServer.Spec.Resources != nil {
		container.Resources = *mcpServer.Spec.Resources
	} else {
		container.Resources = corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("100m"),
				corev1.ResourceMemory: resource.MustParse("128Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("512Mi"),
			},
		}
	}

	applyMCPServerProbes(&container, mcpServer, port)

	return container
}

// applyMCPServerProbes sets liveness and readiness probes based on transport and health path config.
func applyMCPServerProbes(container *corev1.Container, mcpServer *kubemootv1alpha1.MCPServer, port int32) {
	if mcpServer.Spec.Transport == kubemootv1alpha1.TransportStdio {
		return
	}

	if mcpServer.Spec.HealthPath != "" {
		readinessPath := mcpServer.Spec.HealthPath
		if mcpServer.Spec.ReadinessPath != "" {
			readinessPath = mcpServer.Spec.ReadinessPath
		}

		container.LivenessProbe = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: mcpServer.Spec.HealthPath,
					Port: intstr.FromInt32(port),
				},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       30,
			TimeoutSeconds:      5,
			FailureThreshold:    3,
		}
		container.ReadinessProbe = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: readinessPath,
					Port: intstr.FromInt32(port),
				},
			},
			InitialDelaySeconds: 5,
			PeriodSeconds:       10,
			TimeoutSeconds:      3,
			FailureThreshold:    3,
		}
	} else {
		container.LivenessProbe = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				TCPSocket: &corev1.TCPSocketAction{
					Port: intstr.FromInt32(port),
				},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       30,
			TimeoutSeconds:      5,
			FailureThreshold:    3,
		}
		container.ReadinessProbe = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				TCPSocket: &corev1.TCPSocketAction{
					Port: intstr.FromInt32(port),
				},
			},
			InitialDelaySeconds: 5,
			PeriodSeconds:       10,
			TimeoutSeconds:      3,
			FailureThreshold:    3,
		}
	}
}

// applyMCPServerSecurityContext sets container security context based on security mode.
// Returns the seccomp profile for use in pod-level security context.
func applyMCPServerSecurityContext(container *corev1.Container, strictSecurity bool) corev1.SeccompProfile {
	allowPrivilegeEscalation := false
	seccompProfile := corev1.SeccompProfile{
		Type: corev1.SeccompProfileTypeRuntimeDefault,
	}

	if strictSecurity {
		runAsNonRoot := true
		runAsUser := int64(1000)
		runAsGroup := int64(1000)
		container.SecurityContext = &corev1.SecurityContext{
			RunAsNonRoot:             &runAsNonRoot,
			AllowPrivilegeEscalation: &allowPrivilegeEscalation,
			RunAsUser:                &runAsUser,
			RunAsGroup:               &runAsGroup,
			SeccompProfile:           &seccompProfile,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{dropAllCapability},
			},
		}
	} else {
		container.SecurityContext = &corev1.SecurityContext{
			AllowPrivilegeEscalation: &allowPrivilegeEscalation,
			SeccompProfile:           &seccompProfile,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{dropAllCapability},
			},
		}
	}
	return seccompProfile
}

// overlaySecurityContext returns base with every field override sets replaced by
// override's value; fields override leaves unset keep base's value.
func overlaySecurityContext(base, override *corev1.SecurityContext) *corev1.SecurityContext {
	if override == nil {
		return base
	}
	merged := map[string]json.RawMessage{}
	for _, sc := range []*corev1.SecurityContext{base, override} {
		raw, err := json.Marshal(sc)
		if err != nil {
			return base
		}
		fields := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw, &fields); err != nil {
			return base
		}
		for k, v := range fields {
			merged[k] = v
		}
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return base
	}
	out := &corev1.SecurityContext{}
	if err := json.Unmarshal(raw, out); err != nil {
		return base
	}
	return out
}

// buildMCPServerVolumes creates the secret, emptyDir and image volumes of an MCPServer spec, with the
// main container's mounts of them.
func buildMCPServerVolumes(mcpServer *kubemootv1alpha1.MCPServer) ([]corev1.Volume, []corev1.VolumeMount) {
	count := len(mcpServer.Spec.SecretVolumes) + len(mcpServer.Spec.EmptyDirVolumes) + len(mcpServer.Spec.ImageVolumes)
	volumes := make([]corev1.Volume, 0, count)
	volumeMounts := make([]corev1.VolumeMount, 0, count)

	secrets, secretMounts := secretVolumesOf(mcpServer)
	images, imageMounts := imageVolumesOf(mcpServer)
	volumes = append(append(append(volumes, secrets...), emptyDirVolumesOf(mcpServer)...), images...)
	volumeMounts = append(append(append(volumeMounts, secretMounts...), emptyDirVolumeMounts(mcpServer)...), imageMounts...)
	return volumes, volumeMounts
}

// secretVolumesOf is one volume and one mount per SecretVolume, read-only unless the entry says not.
func secretVolumesOf(mcpServer *kubemootv1alpha1.MCPServer) ([]corev1.Volume, []corev1.VolumeMount) {
	volumes := make([]corev1.Volume, 0, len(mcpServer.Spec.SecretVolumes))
	mounts := make([]corev1.VolumeMount, 0, len(mcpServer.Spec.SecretVolumes))
	for i, sv := range mcpServer.Spec.SecretVolumes {
		volumeName := fmt.Sprintf("secret-vol-%d", i)
		readOnly := true
		if sv.ReadOnly != nil {
			readOnly = *sv.ReadOnly
		}

		volumes = append(volumes, corev1.Volume{
			Name: volumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: sv.Name,
				},
			},
		})

		mount := corev1.VolumeMount{
			Name:      volumeName,
			MountPath: sv.MountPath,
			ReadOnly:  readOnly,
		}
		if sv.SubPath != "" {
			mount.SubPath = sv.SubPath
		}
		mounts = append(mounts, mount)
	}
	return volumes, mounts
}

// emptyDirVolumesOf is one volume per EmptyDirVolume; emptyDirVolumeMounts has their mounts.
func emptyDirVolumesOf(mcpServer *kubemootv1alpha1.MCPServer) []corev1.Volume {
	volumes := make([]corev1.Volume, 0, len(mcpServer.Spec.EmptyDirVolumes))
	for i, ev := range mcpServer.Spec.EmptyDirVolumes {
		emptyDirSource := &corev1.EmptyDirVolumeSource{}
		if ev.SizeLimit != "" {
			quantity := resource.MustParse(ev.SizeLimit)
			emptyDirSource.SizeLimit = &quantity
		}

		volumes = append(volumes, corev1.Volume{
			Name: emptyDirVolumeName(i),
			VolumeSource: corev1.VolumeSource{
				EmptyDir: emptyDirSource,
			},
		})
	}
	return volumes
}

// imageVolumesOf is one image volume and one read-only mount per ImageVolume. The image is pulled when
// the node lacks it: the reference names a digest, so what is kept is what is asked for.
func imageVolumesOf(mcpServer *kubemootv1alpha1.MCPServer) ([]corev1.Volume, []corev1.VolumeMount) {
	volumes := make([]corev1.Volume, 0, len(mcpServer.Spec.ImageVolumes))
	mounts := make([]corev1.VolumeMount, 0, len(mcpServer.Spec.ImageVolumes))
	for i, iv := range mcpServer.Spec.ImageVolumes {
		volumeName := fmt.Sprintf("image-vol-%d", i)
		volumes = append(volumes, corev1.Volume{
			Name: volumeName,
			VolumeSource: corev1.VolumeSource{
				Image: &corev1.ImageVolumeSource{Reference: iv.Image, PullPolicy: corev1.PullIfNotPresent},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{Name: volumeName, MountPath: iv.MountPath, ReadOnly: true})
	}
	return volumes, mounts
}

// applyBridgeSidecar adds an MCP bridge sidecar for stdio transport if injection is enabled.
// Returns updated init containers, volumes, and main container.
func (r *MCPServerReconciler) applyBridgeSidecar(
	mcpServer *kubemootv1alpha1.MCPServer,
	container corev1.Container,
	volumes []corev1.Volume,
	volumeMounts []corev1.VolumeMount,
) ([]corev1.Container, []corev1.Volume, corev1.Container) {
	if mcpServer.Spec.Transport != kubemootv1alpha1.TransportStdio {
		return nil, volumes, container
	}

	if !mcpServerProxyEnabled(mcpServer) {
		return nil, volumes, container
	}

	proxyPort := mcpServerProxyPort(mcpServer)

	bridgeImage := r.resolveBridgeImage(mcpServer)

	pipesVolName := "mcp-pipes"
	volumes = append(volumes, corev1.Volume{
		Name: pipesVolName,
		VolumeSource: corev1.VolumeSource{
			EmptyDir: &corev1.EmptyDirVolumeSource{},
		},
	})

	restartAlways := corev1.ContainerRestartPolicyAlways
	bridgeResources := defaultBridgeResources()
	bridgeContainer := corev1.Container{
		Name:            "mcp-bridge",
		Image:           bridgeImage,
		ImagePullPolicy: corev1.PullIfNotPresent,
		RestartPolicy:   &restartAlways,
		Args: []string{
			"--port", fmt.Sprintf("%d", proxyPort),
			"--healthz", "/healthz",
			"--pipe-dir", bridgePipeDir,
		},
		Ports: []corev1.ContainerPort{{
			Name:          portNameHTTP,
			ContainerPort: proxyPort,
			Protocol:      corev1.ProtocolTCP,
		}},
		VolumeMounts: []corev1.VolumeMount{{
			Name:      pipesVolName,
			MountPath: bridgePipeDir,
		}},
		Env:             gomem.With(nil, bridgeResources),
		Resources:       bridgeResources,
		SecurityContext: container.SecurityContext,
		// Three-probe lifecycle. The crucial constraint: the MAIN
		// container runs the MCP server THROUGH this bridge in exec mode
		// (see the exec-redirect below), and Kubernetes gates the main
		// container's start on this sidecar passing its STARTUP probe.
		//
		// The startup probe therefore CANNOT be any HTTP health endpoint,
		// because every one of the bridge's HTTP endpoints depends on the
		// MCP server being up:
		//   /healthz → 200 only when the MCP server has connected to the
		//              pipes (bridge.connected) — but the MCP server is the
		//              gated main container, so it can never connect.
		//   /readyz  → 200 only after the self-initialize handshake, which
		//              also needs the MCP server running.
		// Either one deadlocks: main container waits on the probe, the
		// probe waits on the main container. (Observed 2026-05-26: every
		// MCP server stuck in PodInitializing, bridge SIGTERM'd every 120s.)
		//
		// startup → TCP on the bridge port: succeeds the instant the bridge
		//   process is listening — independent of the MCP server. This is
		//   the correct gate (it means "the bridge is up and the pipe FIFOs
		//   exist, so the MCP server can be launched") and breaks the
		//   deadlock. The main container starts, the MCP server connects to
		//   the pipes, and only THEN can the HTTP handshake complete.
		// readiness → /readyz: gates SERVICE routing (not main-container
		//   start) on the completed MCP initialize handshake, so the pod
		//   only receives traffic once tools are actually answerable.
		// liveness → /healthz: once connected, a dropped pipe connection
		//   restarts the bridge.
		StartupProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				TCPSocket: &corev1.TCPSocketAction{
					Port: intstr.FromInt32(proxyPort),
				},
			},
			PeriodSeconds:    2,
			TimeoutSeconds:   2,
			FailureThreshold: 60, // 120s budget for bridge process listen
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: "/readyz",
					Port: intstr.FromInt32(proxyPort),
				},
			},
			InitialDelaySeconds: 2,
			PeriodSeconds:       5,
			TimeoutSeconds:      3,
			FailureThreshold:    3,
		},
		LivenessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: "/healthz",
					Port: intstr.FromInt32(proxyPort),
				},
			},
			InitialDelaySeconds: 5,
			PeriodSeconds:       30,
			TimeoutSeconds:      5,
			FailureThreshold:    3,
		},
	}

	// Redirect main container's stdio through bridge exec mode
	var cmdParts []string
	if len(container.Command) > 0 {
		cmdParts = append(cmdParts, container.Command...)
		cmdParts = append(cmdParts, container.Args...)
	} else if len(container.Args) > 0 {
		cmdParts = container.Args
	}

	execArgs := append([]string{"exec", "--pipe-dir", bridgePipeDir, "--"}, cmdParts...)
	container.Command = []string{"/pipes/kubemoot-mcp-bridge"}
	container.Args = execArgs

	volumeMounts = append(volumeMounts, corev1.VolumeMount{
		Name:      pipesVolName,
		MountPath: bridgePipeDir,
	})
	container.VolumeMounts = volumeMounts

	container.Ports = nil
	container.LivenessProbe = nil
	container.ReadinessProbe = nil

	return []corev1.Container{bridgeContainer}, volumes, container
}

// resolveBridgeImage determines the bridge image from per-MCPServer override, KubemootConfig, or fallback.
func (r *MCPServerReconciler) resolveBridgeImage(mcpServer *kubemootv1alpha1.MCPServer) string {
	if mcpServer.Spec.ProxyInjection != nil && mcpServer.Spec.ProxyInjection.Image != "" {
		return mcpServer.Spec.ProxyInjection.Image
	}
	if r.ConfigCache != nil {
		return r.ConfigCache.GetMcpBridgeImage()
	}
	return FallbackMcpBridgeImage
}

// reconcileService creates or updates the MCP server Service
func (r *MCPServerReconciler) reconcileService(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (*corev1.Service, error) {
	log := logf.FromContext(ctx)

	service := &corev1.Service{}
	serviceName := types.NamespacedName{
		Name:      boundedName(mcpServer.Name),
		Namespace: mcpServer.Namespace,
	}

	err := r.Get(ctx, serviceName, service)
	if err != nil && !errors.IsNotFound(err) {
		return nil, err
	}

	port := mcpServerServicePort(mcpServer)
	labels := mcpServerPodLabels(mcpServer)

	desiredService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      boundedName(mcpServer.Name),
			Namespace: mcpServer.Namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Selector: labels,
			Ports: []corev1.ServicePort{
				{
					Name:       "mcp",
					Port:       port,
					TargetPort: intstr.FromInt32(port),
					Protocol:   corev1.ProtocolTCP,
				},
			},
			Type: corev1.ServiceTypeClusterIP,
			// Session affinity is REQUIRED for the MCP stdio/SSE transport with
			// replicas > 1. The gateway holds one SSE GET stream (bound to a
			// sessionId on ONE pod) and POSTs tool requests to
			// /message?sessionId=. Without affinity the Service round-robins, so
			// a POST can land on a different replica than the one holding the SSE
			// stream — that pod doesn't know the session, the response never
			// arrives on the gateway's stream, and the call dies on a 30s
			// timeout (observed 2026-05-27: prometheus-mcp replicas=2, gateway
			// looping "Did not observe any item within 30000ms / re-initializing"
			// after a crew roll reshuffled pods). ClientIP affinity pins all of
			// the gateway's connections (one source IP) to one backend pod, so
			// SSE stream and POSTs stay coherent. Was masked before by manually
			// restarting the gateway — this is the durable fix.
			SessionAffinity: corev1.ServiceAffinityClientIP,
		},
	}

	if errors.IsNotFound(err) {
		log.Info("Creating Service", "name", mcpServer.Name)
		if err := controllerutil.SetControllerReference(mcpServer, desiredService, r.Scheme); err != nil {
			return nil, err
		}
		if err := r.Create(ctx, desiredService); err != nil {
			return nil, err
		}
		return desiredService, nil
	}

	// Update existing service. Apply SessionAffinity too so already-created
	// Services pick up the fix on reconcile (no manual delete needed).
	service.Spec.Selector = desiredService.Spec.Selector
	service.Spec.Ports = desiredService.Spec.Ports
	service.Spec.SessionAffinity = desiredService.Spec.SessionAffinity
	if err := r.Update(ctx, service); err != nil {
		return nil, err
	}

	return service, nil
}

// handleDeletion handles MCPServer deletion
func (r *MCPServerReconciler) handleDeletion(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if !controllerutil.ContainsFinalizer(mcpServer, mcpServerFinalizer) {
		return ctrl.Result{}, nil
	}

	log.Info("Handling MCPServer deletion", "name", mcpServer.Name)
	if r.NATSPublisher != nil {
		r.NATSPublisher.ForgetPublished(statusSubject(mcpServer.Name))
		r.NATSPublisher.ForgetPublished(trialSubject(mcpServer.Name))
	}

	// Deployment and Service will be garbage collected via owner references

	// Remove finalizer
	if err := removeFinalizer(ctx, r.Client, mcpServer, mcpServerFinalizer); err != nil {
		return ctrl.Result{}, err
	}

	log.Info("MCPServer deleted successfully", "name", mcpServer.Name)
	return ctrl.Result{}, nil
}

// updateStatusFromDeployment updates MCPServer status based on Deployment state
func (r *MCPServerReconciler) updateStatusFromDeployment(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, deployment *appsv1.Deployment) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	phase, ready, message := determineDeploymentPhase(deployment)

	if ready {
		if mcpServer.Status.Phase != phaseReady {
			r.recordDeploymentTrial(ctx, mcpServer, true, message)
		}
		if mcpServerToolIndexed(mcpServer) {
			if err := r.ensureToolIndexed(ctx, mcpServer); err != nil {
				log.Error(err, "Failed to ensure tool indexing", "mcpServer", mcpServer.Name)
			}
		}
	}

	r.recordFailedDeploymentTrial(ctx, mcpServer, deployment, ready)

	endpoint := buildMCPServerEndpoint(mcpServer)

	return r.updateStatus(ctx, mcpServer, phase, ready, message,
		withEndpoint(endpoint),
		// mcpServer is the copy withResolvedImage made, so spec.image is the resolved image.
		withImage(mcpServer.Spec.Image),
		withReplicas(deployment.Status.Replicas, deployment.Status.AvailableReplicas),
		withCapabilities(mcpServer.Spec.Capabilities))
}

// determineDeploymentPhase derives phase, readiness, and message from Deployment status.
func determineDeploymentPhase(deployment *appsv1.Deployment) (string, bool, string) {
	if deployment.Status.ReadyReplicas > 0 && deployment.Status.ReadyReplicas == deployment.Status.Replicas {
		return phaseReady, true, fmt.Sprintf("%d/%d replicas ready", deployment.Status.ReadyReplicas, deployment.Status.Replicas)
	}
	if deployment.Status.ReadyReplicas > 0 {
		return "Degraded", false, fmt.Sprintf("%d/%d replicas ready", deployment.Status.ReadyReplicas, deployment.Status.Replicas)
	}
	return phaseDeploying, false, "Deployment in progress"
}

// recordFailedDeploymentTrial checks for stalled deployments and records a failed trial.
func (r *MCPServerReconciler) recordFailedDeploymentTrial(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, deployment *appsv1.Deployment, ready bool) {
	if ready || mcpServer.Status.Phase != phaseDeploying || deployment.Status.Replicas == 0 || deployment.Status.ReadyReplicas > 0 {
		return
	}
	for _, cond := range deployment.Status.Conditions {
		if cond.Type == "Progressing" && cond.Status == "False" {
			r.recordDeploymentTrial(ctx, mcpServer, false, cond.Message)
			return
		}
	}
}

// boundedName returns name unchanged when it fits Kubernetes' 63-char limit for
// resource names and label values; otherwise it truncates to 54 chars and appends
// a short hash of the full name (54 + 1 + 8 = 63) so the result stays unique,
// stable, and a valid DNS-1123 label. An MCPServer name is the crew's Helm
// fullname plus the component suffix, which can exceed 63 chars (e.g. a "-prose"
// crew variant doubles the prefix); without bounding, the Service create and the
// Deployment label/selector fail validation and that MCP silently never deploys.
// Short names pass through unchanged, so existing deployments are not disturbed.
func boundedName(name string) string {
	const maxLen = 63
	if len(name) <= maxLen {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return name[:54] + "-" + hex.EncodeToString(sum[:])[:8]
}

// buildMCPServerEndpoint constructs the service endpoint URL for an MCPServer.
func buildMCPServerEndpoint(mcpServer *kubemootv1alpha1.MCPServer) string {
	if !shouldCreateMCPServerService(mcpServer) {
		return ""
	}
	return toolIndexEndpoint(mcpServer)
}

// mcpServerToolIndexed reports whether the operator indexes the server's tools: the registry is
// on, and the server has a pod and a Service to read them from (an external server has neither).
func mcpServerToolIndexed(mcpServer *kubemootv1alpha1.MCPServer) bool {
	return mcpServer.Spec.ExternalEndpoint == "" && mcpServer.Spec.Registry != nil &&
		kubemootv1alpha1.BoolOrTrue(mcpServer.Spec.Registry.Enabled) && shouldCreateMCPServerService(mcpServer)
}

// retireStaleToolIndex deletes the tool index RAGSource of a server that no longer has one: its
// registry was turned off, it moved to stdio with the proxy off, or it became an external server. The
// RAGSource, its indexer Job and its query service would otherwise keep indexing an address that no
// longer answers. Only a RAGSource the operator generated is deleted; Job and pods go with it by
// owner reference.
func (r *MCPServerReconciler) retireStaleToolIndex(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) {
	if mcpServerToolIndexed(mcpServer) {
		return
	}
	rs := &kubemootv1alpha1.RAGSource{}
	if err := r.Get(ctx, types.NamespacedName{Name: mcpServerToolIndexName(mcpServer), Namespace: mcpServer.Namespace}, rs); err != nil {
		return
	}
	deleteGeneratedRAGSource(ctx, r.Client, mcpServer, rs)
}

// mcpServerToolIndexName is the name of the RAGSource the operator generates for the server's
// tool index, which is also what labels its indexer Job's pods and what the server's ingress
// policy admits.
func mcpServerToolIndexName(mcpServer *kubemootv1alpha1.MCPServer) string {
	return boundedName(mcpServer.Name + "-tools")
}

// defaultMCPServerPort is the port an MCPServer serves on when it names none.
const defaultMCPServerPort = int32(3000)

// toolIndexTransport is how the tool index speaks MCP to the server: the stdio bridge serves SSE,
// an HTTP server serves streamable HTTP.
func toolIndexTransport(mcpServer *kubemootv1alpha1.MCPServer) string {
	if mcpServer.Spec.Transport == kubemootv1alpha1.TransportStdio {
		return kubemootv1alpha1.MCPServerTransportSSE
	}
	return kubemootv1alpha1.MCPServerTransportStreamableHTTP
}

// toolIndexEndpoint is the address the tool index reads an MCPServer's tools from: its Service, on
// the port the Service exposes (the bridge's for a stdio server with proxy injection). It is the
// same port the server's ingress policy admits, because both come from mcpServerServicePort.
func toolIndexEndpoint(mcpServer *kubemootv1alpha1.MCPServer) string {
	return fmt.Sprintf(svcEndpointFmt, boundedName(mcpServer.Name), mcpServer.Namespace, mcpServerServicePort(mcpServer))
}

// ensureToolIndexed creates or updates a RAGSource for indexing tools from this MCPServer.
// Requires the installation's vector store (KubemootConfig spec.vectorStore); skips when not set.
func (r *MCPServerReconciler) ensureToolIndexed(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) error {
	log := logf.FromContext(ctx)

	// Skip tool indexing when the installation has no vector store
	if r.ConfigCache.GetVectorStore() == nil {
		log.V(1).Info("Skipping tool indexing: no vectorStore configured in KubemootConfig", "mcpServer", mcpServer.Name)
		return nil
	}

	want := buildMCPServerToolIndexRAGSource(mcpServer, r.ConfigCache.GetEmbeddingModel())

	existing := &kubemootv1alpha1.RAGSource{}
	err := r.Get(ctx, types.NamespacedName{Name: want.Name, Namespace: mcpServer.Namespace}, existing)
	if err == nil {
		// RAGSource exists: keep the fields this generator owns in step with what it wants now
		// (the registry endpoint and the installation's default embedding model).
		changed, err := patchGeneratedRAGSource(ctx, r.Client, r.Recorder, mcpServer, existing, func(spec *kubemootv1alpha1.RAGSourceSpec) {
			applyMCPServerSource(spec, want.Spec.Source.MCPServer)
			applyEmbeddingModel(spec, want.Spec.EmbeddingModelRef)
		})
		if changed && err == nil {
			log.Info("Updated the tool index RAGSource to the desired spec", "mcpServer", mcpServer.Name, "ragSource", want.Name)
		}
		return err
	}
	if !errors.IsNotFound(err) {
		return err
	}

	log.Info("Creating RAGSource for tool indexing", "mcpServer", mcpServer.Name, "ragSource", want.Name)
	// Set owner reference for garbage collection
	if err := controllerutil.SetControllerReference(mcpServer, want, r.Scheme); err != nil {
		return err
	}
	return r.Create(ctx, want)
}

// buildMCPServerToolIndexRAGSource is the RAGSource that indexes an MCPServer's tools, as the
// operator wants it now: the one description both its creation and every later reconcile use.
func buildMCPServerToolIndexRAGSource(mcpServer *kubemootv1alpha1.MCPServer, embeddingModel string) *kubemootv1alpha1.RAGSource {
	authSecret, authHeader := registryAuthSecretName(mcpServer), registryAuthHeader(mcpServer)
	return &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mcpServerToolIndexName(mcpServer),
			Namespace: mcpServer.Namespace,
			Labels: map[string]string{
				labelManagedBy:          managedByValue,
				labelComponent:          componentToolIndex,
				"kubemoot.ai/mcpserver": boundedName(mcpServer.Name),
			},
		},
		Spec: kubemootv1alpha1.RAGSourceSpec{
			Source: kubemootv1alpha1.SourceConfig{
				Type: kubemootv1alpha1.RAGSourceTypeMCPServer,
				MCPServer: &kubemootv1alpha1.RAGMCPServerSource{
					URL:           toolIndexEndpoint(mcpServer),
					Transport:     toolIndexTransport(mcpServer),
					Name:          mcpServer.Name,
					AuthSecretRef: authSecret,
					AuthHeader:    authHeader,
				},
			},
			EmbeddingModelRef: embeddingModel,
		},
	}
}

// Status update options
type statusOption func(*kubemootv1alpha1.MCPServerStatus)

func withEndpoint(endpoint string) statusOption {
	return func(s *kubemootv1alpha1.MCPServerStatus) {
		s.Endpoint = endpoint
	}
}

func withImage(image string) statusOption {
	return func(s *kubemootv1alpha1.MCPServerStatus) {
		s.Image = image
	}
}

func withReplicas(replicas, available int32) statusOption {
	return func(s *kubemootv1alpha1.MCPServerStatus) {
		s.Replicas = replicas
		s.AvailableReplicas = available
	}
}

func withCapabilities(caps []string) statusOption {
	return func(s *kubemootv1alpha1.MCPServerStatus) {
		s.Capabilities = caps
	}
}

// updateStatus updates the MCPServer status
func (r *MCPServerReconciler) updateStatus(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, phase string, ready bool, message string, opts ...statusOption) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	mcpServer.Status.Phase = phase
	mcpServer.Status.Ready = ready
	mcpServer.Status.Message = message

	// Apply options
	for _, opt := range opts {
		opt(&mcpServer.Status)
	}

	// Set condition
	condition := metav1.Condition{
		Type:               conditionTypeReady,
		Status:             metav1.ConditionFalse,
		Reason:             phase,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	}
	if ready {
		condition.Status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&mcpServer.Status.Conditions, condition)
	reportProjectedToken(mcpServer)

	if err := r.Status().Update(ctx, mcpServer); err != nil {
		log.Error(err, "Failed to update MCPServer status")
		return ctrl.Result{}, err
	}

	// Publish status change to NATS
	if r.NATSPublisher != nil {
		_ = r.NATSPublisher.PublishOnChange(
			statusSubject(mcpServer.Name),
			map[string]interface{}{
				jsonKeyName:    mcpServer.Name,
				jsonKeyPhase:   phase,
				"ready":        ready,
				"replicas":     mcpServer.Status.Replicas,
				jsonKeyMessage: message,
			},
		)
	}

	// Requeue to check deployment progress
	if !ready {
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
	}

	return ctrl.Result{RequeueAfter: 60 * time.Second}, nil
}

// recordDeploymentTrial creates or updates an MCPServerReport with the deployment outcome
func (r *MCPServerReconciler) recordDeploymentTrial(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, success bool, message string) {
	log := logf.FromContext(ctx)

	// Build a sanitized report name from the MCPServer name
	reportName := boundedName(mcpServer.Name)

	// Look up or create the MCPServerReport
	report := &kubemootv1alpha1.MCPServerReport{}
	err := r.Get(ctx, types.NamespacedName{Name: reportName, Namespace: mcpServer.Namespace}, report)

	if errors.IsNotFound(err) {
		// Create new report
		report = &kubemootv1alpha1.MCPServerReport{
			ObjectMeta: metav1.ObjectMeta{
				Name:      reportName,
				Namespace: mcpServer.Namespace,
				Labels: map[string]string{
					labelManagedBy: managedByValue,
				},
			},
			Spec: kubemootv1alpha1.MCPServerReportSpec{
				ServerName:   mcpServer.Name,
				RegistryType: mcpServer.Annotations["kubemoot.ai/registry-type"],
				GitHubURL:    mcpServer.Annotations["kubemoot.ai/github-url"],
			},
		}
		if err := r.Create(ctx, report); err != nil {
			log.Error(err, "Failed to create MCPServerReport", "report", reportName)
			return
		}
		log.Info("Created MCPServerReport", "report", reportName)
	} else if err != nil {
		log.Error(err, "Failed to get MCPServerReport", "report", reportName)
		return
	}

	// Build trial record
	now := metav1.Now()
	trial := kubemootv1alpha1.TrialRecord{
		Version:   mcpServer.Labels[labelVersion],
		Transport: string(mcpServer.Spec.Transport),
		Image:     mcpServer.Spec.Image,
		TestedAt:  &now,
		Phase:     string(kubemootv1alpha1.TrialPhaseDeploy),
		Success:   success,
	}
	if !success {
		trial.ErrorMessage = message
	}

	// Append trial, trim to max
	report.Status.Trials = append(report.Status.Trials, trial)
	if len(report.Status.Trials) > maxReportTrials {
		report.Status.Trials = report.Status.Trials[len(report.Status.Trials)-maxReportTrials:]
	}

	// Ensure verdict is set (CRD enum validation rejects empty string)
	if report.Status.Verdict == "" {
		report.Status.Verdict = "untested"
	}

	if err := r.Status().Update(ctx, report); err != nil {
		log.Error(err, "Failed to update MCPServerReport with trial", "report", reportName)
		return
	}

	// Publish trial event to NATS
	if r.NATSPublisher != nil {
		_ = r.NATSPublisher.PublishOnChange(
			trialSubject(mcpServer.Name),
			map[string]interface{}{
				jsonKeyServer:  mcpServer.Name,
				jsonKeyPhase:   "deploy",
				jsonKeySuccess: success,
				"transport":    string(mcpServer.Spec.Transport),
				"version":      mcpServer.Labels[labelVersion],
				"image":        mcpServer.Spec.Image,
				jsonKeyMessage: message,
			},
		)
	}
}

func int64Ptr(i int64) *int64 {
	return &i
}

func boolPtr(b bool) *bool {
	return &b
}

// SetupWithManager sets up the controller with the Manager.
func (r *MCPServerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.MCPServer{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		// A key Secret that is deleted is made again, and the pod rolls onto the new key.
		Owns(&corev1.Secret{}).
		Owns(&networkingv1.NetworkPolicy{}).
		// Re-check the credential when the Secret that holds it appears or changes.
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.findMCPServersForSecret)).
		// A Service an egress block names appearing or changing updates the rule built from it.
		Watches(&corev1.Service{}, enqueueMCPServersForService(mgr.GetClient())).
		// A shared server's ingress names the namespaces that hold a Crew.
		Watches(&kubemootv1alpha1.Crew{}, enqueueSharedMCPServers(mgr.GetClient()), builder.WithPredicates(crewLifecyclePredicate())).
		// A server that takes the namespace's only Crew as its crew follows that Crew appearing or going.
		Watches(&kubemootv1alpha1.Crew{}, enqueueNamespaceMCPServers(mgr.GetClient()), builder.WithPredicates(crewLifecyclePredicate())).
		// Re-reconcile the MCP servers that ask for a RuntimeClass when it is created or
		// deleted. See agent_runtimeclass.go.
		Watches(&nodev1.RuntimeClass{}, handler.EnqueueRequestsFromMapFunc(r.runtimeClassRequests),
			builder.WithPredicates(runtimeClassAppearsOrGoes())).
		// A calling server follows the agents whose accounts it must not share, and its gateway.
		Watches(&kubemootv1alpha1.Agent{}, enqueueCallingServers(mgr.GetClient()),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Watches(&kubemootv1alpha1.MCPGateway{}, enqueueCallingServers(mgr.GetClient())).
		// Calling servers follow each other: two that name one account are both refused.
		Watches(&kubemootv1alpha1.MCPServer{}, enqueueCallingServers(mgr.GetClient()),
			builder.WithPredicates(callingServerChanged())).
		Named("mcpserver").
		WithOptions(controller.Options{MaxConcurrentReconciles: 3}).
		// Re-reconcile every MCPServer when KubemootConfig changes so a
		// mcpBridge image bump propagates to the bridge sidecar without
		// per-CR annotation. See kubemootconfig_propagation.go.
		Watches(
			&kubemootv1alpha1.KubemootConfig{},
			enqueueAllOnKubemootConfigChange(mgr.GetClient(), r.ConfigCache,
				func() client.ObjectList { return &kubemootv1alpha1.MCPServerList{} },
				"mcpserver"),
		).
		Complete(r)
}

// AnnotationNATSConnection on an MCPServer names the built-in NATS access profile its pod needs
// (workspace-read, scheduled or materializer; "true" means workspace-read). The operator mints
// one user with that profile for the crew the server serves (AnnotationNATSCrew) and mounts its
// credential into the containers named by AnnotationNATSContainers, or the main container only
// when none is named. A server with no annotation holds no NATS credential.
const AnnotationNATSConnection = "kubemoot.ai/nats-connection"

// AnnotationNATSCrew names the crew whose assets the profile is granted on.
const AnnotationNATSCrew = "kubemoot.ai/nats-crew"

// AnnotationNATSContainers lists, comma separated, the containers that receive the credential.
const AnnotationNATSContainers = "kubemoot.ai/nats-containers"

// natsProfiles are the profiles an MCPServer may ask for.
var natsProfiles = []string{
	meshcontract.ComponentWorkspace, meshcontract.ComponentScheduling, meshcontract.ComponentMaterializer,
}

// natsClusterProfile is the profile of the accelerator MCP server the operator chart installs: a user of
// the KUBEMOOT account, not of a crew. Only an MCPServer in the operator's namespace may ask for it.
const natsClusterProfile = meshcontract.ClusterAccelerator

// natsAccessOf reads the MCPServer's NATS access: the profile and the crew. ok is false when the
// server asks for none, or names a profile or crew that does not exist: it then gets no credential.
//
// A server that declares no annotation still gets its access when the operator can tell both
// answers from what the server already says: the workspace-access image on a server with
// egress.bus takes the workspace-read profile, and its crew is the kubemoot.ai/crew label, else the
// one Crew of its namespace (crews lists the namespace's Crews). A namespace with several Crews
// and no label names no crew, so the server gets none rather than a guessed one.
func natsAccessOf(s *kubemootv1alpha1.MCPServer, crews []string) (profile, crew string, ok bool) {
	profile = s.Annotations[AnnotationNATSConnection]
	if profile == "" {
		profile = impliedNATSProfile(s)
	}
	if profile == valueTrue {
		profile = meshcontract.ComponentWorkspace
	}
	crew = s.Annotations[AnnotationNATSCrew]
	if crew == "" {
		crew = impliedNATSCrew(s, crews)
	}
	return profile, crew, slices.Contains(natsProfiles, profile) && crew != ""
}

// impliedNATSProfile is the profile of a server that reads the bus and declares none: the workspace
// server (spec.kubemootImage workspaceAccess, egress.bus) is the one that reads the workspace.
func impliedNATSProfile(s *kubemootv1alpha1.MCPServer) string {
	if s.Spec.Egress != nil && s.Spec.Egress.Bus && isWorkspaceAccessImage(s.Spec.KubemootImage) {
		return meshcontract.ComponentWorkspace
	}
	return ""
}

// impliedNATSCrew is the crew of a server that names none: the crew label, else the namespace's only
// Crew, else none.
func impliedNATSCrew(s *kubemootv1alpha1.MCPServer, crews []string) string {
	if c := s.Labels[labelCrew]; c != "" {
		return c
	}
	if len(crews) == 1 {
		return crews[0]
	}
	return ""
}

// withNATSAccess returns a copy of mcpServer whose annotations state the access natsAccessOf resolves,
// so the Deployment is built from one answer. A server that resolves to none is returned as it is.
func (r *MCPServerReconciler) withNATSAccess(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (*kubemootv1alpha1.MCPServer, error) {
	if mcpServer.Annotations[AnnotationNATSConnection] != "" && mcpServer.Annotations[AnnotationNATSCrew] != "" {
		return mcpServer, nil
	}
	names, err := crewNamesIn(ctx, r.Client, mcpServer.Namespace)
	if err != nil {
		return nil, err
	}
	profile, crew, ok := natsAccessOf(mcpServer, names)
	if !ok {
		return mcpServer, nil
	}
	out := mcpServer.DeepCopy()
	if out.Annotations == nil {
		out.Annotations = map[string]string{}
	}
	out.Annotations[AnnotationNATSConnection], out.Annotations[AnnotationNATSCrew] = profile, crew
	return out, nil
}

// crewNamesIn lists the names of the live Crews in the namespace.
func crewNamesIn(ctx context.Context, cli client.Reader, namespace string) ([]string, error) {
	crews := &kubemootv1alpha1.CrewList{}
	if err := cli.List(ctx, crews, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	return liveCrewNames(crews.Items), nil
}

// liveCrewNames are the names of the Crews not being deleted: the bus reconciler and the Deployment
// builder resolve a server's crew from the same list, so they never disagree during a deletion.
func liveCrewNames(crews []kubemootv1alpha1.Crew) []string {
	names := make([]string, 0, len(crews))
	for i := range crews {
		if crews[i].DeletionTimestamp.IsZero() {
			names = append(names, crews[i].Name)
		}
	}
	return names
}

// natsContainersOf is the containers that get the credential: those the annotation names, else the
// first container (the server itself).
func natsContainersOf(s *kubemootv1alpha1.MCPServer, spec *corev1.PodSpec) []string {
	if v := s.Annotations[AnnotationNATSContainers]; v != "" {
		var out []string
		for _, n := range strings.Split(v, ",") {
			if n = strings.TrimSpace(n); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	if len(spec.Containers) == 0 {
		return nil
	}
	return []string{spec.Containers[0].Name}
}

// statusSubject is the operator subject an MCPServer's status is published on.
func statusSubject(serverName string) string {
	return fmt.Sprintf("kubemoot.operator.mcpserver.%s.status", serverName)
}

// trialSubject is the chronicle subject an MCPServer's deployment trial is published on.
// A repeat of the same outcome is not republished; the MCPServerReport keeps every trial.
func trialSubject(serverName string) string {
	return fmt.Sprintf("kubemoot.chronicle.%s.trial", serverName)
}
