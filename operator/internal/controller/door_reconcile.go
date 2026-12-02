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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gomem"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/httporigin"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	meshcontract "github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// doorReconciler builds and keeps the objects of a door: its ServiceAccount, RBAC, serving
// certificate, Deployment, Service, route and network policies. The Moot's reconciler runs it
// for the Moot's door and the Crew's reconciler for the own door of a crew in a namespace with no
// Moot; they hold the same install settings, so both build the same objects the same way.
type doorReconciler struct {
	client.Client
	Scheme      *runtime.Scheme
	ConfigCache *ConfigCache
	NetPol      *NetPolicySync
	// GatewayTLS issues the doors' serving certificates. Nil serves them plain.
	GatewayTLS *GatewayTLS
	Recorder   events.EventRecorder
	// AskerPolicyHosts are the policy decision point hosts this install trusts for an external
	// askers rule.
	AskerPolicyHosts identity.PolicyHosts
	// AccountBrokerURL is the liaison's account broker, given to a door that leases accounts or
	// whose askers rule is connectedAccount. Empty gives none.
	AccountBrokerURL string
	// MemoryStore is the Moot store, given to the Moot's door so it exports and erases memory and
	// conversations through it. Nil, or a store serving another namespace, gives the door none.
	MemoryStore StoreEndpoint
}

// doors is the door machinery of a Crew reconciler.
func (r *CrewReconciler) doors() doorReconciler {
	return doorReconciler{
		Client: r.Client, Scheme: r.Scheme, ConfigCache: r.ConfigCache, NetPol: r.NetPol,
		GatewayTLS: r.GatewayTLS, Recorder: r.Recorder, AskerPolicyHosts: r.AskerPolicyHosts,
		AccountBrokerURL: r.AccountBrokerURL,
	}
}

// reconcileNetworkPolicies applies the policy that admits callers from outside the namespace to
// the door, or removes it when there is no door.
func (r doorReconciler) reconcileNetworkPolicies(ctx context.Context, d door) error {
	if r.NetPol == nil {
		return nil
	}
	g := netpol.GatewayProxy{Crew: d.netpolCrew(), Namespace: d.namespace, Allowed: d.allowedIngress()}
	objects := netpol.DiscussionGatewayIngress(r.NetPol.Resolved(), g)
	// The lease policy exists from the same reconcile that labels the pod, and the network
	// policies are applied before the Deployment, so the serving port is never closed.
	if d.leases() {
		objects = append(objects, netpol.DiscussionGatewayLeaseIngress(r.NetPol.Resolved(), d.netpolCrew(), d.namespace)...)
	}
	return r.NetPol.Apply(ctx, d.owner, d.namespace, objects)
}

// reconcile brings up the door and reports whether its Deployment has a ready replica.
func (r doorReconciler) reconcile(ctx context.Context, d door) (ready bool, err error) {
	if err := r.reconcileServiceAccount(ctx, d); err != nil {
		return false, fmt.Errorf("reconcile ServiceAccount: %w", err)
	}
	if err := r.reconcileRBAC(ctx, d); err != nil {
		return false, fmt.Errorf("reconcile RBAC: %w", err)
	}
	if err := r.reconcileGatewayCert(ctx, d); err != nil {
		return false, fmt.Errorf("issue the door's TLS certificate: %w", err)
	}
	if err := r.reconcilePersonKey(ctx, d); err != nil {
		return false, err
	}
	deployment, err := r.reconcileDeployment(ctx, d)
	if err != nil {
		return false, fmt.Errorf("reconcile deployment: %w", err)
	}
	if err := r.reconcileService(ctx, d); err != nil {
		return false, fmt.Errorf("reconcile service: %w", err)
	}
	if err := r.reconcileHTTPRoute(ctx, d); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to reconcile HTTPRoute: the door may not be reachable through the Gateway")
	}
	return deployment.Status.ReadyReplicas > 0, nil
}

func (r doorReconciler) reconcileServiceAccount(ctx context.Context, d door) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: d.name, Namespace: d.namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = d.labels()
		return controllerutil.SetControllerReference(d.owner, sa, r.Scheme)
	})
	return err
}

// verbList is the Kubernetes verb for listing.
const verbList = "list"

// doorClusterRules are the rights every door has: read the Agents (to find a coordinator) and the
// Crews (to list the crews it serves and read each one's own restriction), and the rights the
// access it enforces needs.
func doorClusterRules(access *kubemootv1alpha1.DiscussionAccess) []rbacv1.PolicyRule {
	access2 := gatewayAccessRules(access)
	rules := make([]rbacv1.PolicyRule, 0, 2+len(access2))
	rules = append(rules,
		rbacv1.PolicyRule{APIGroups: []string{"kubemoot.ai"}, Resources: []string{"agents"}, Verbs: []string{verbGet, verbList}},
		rbacv1.PolicyRule{APIGroups: []string{"kubemoot.ai"}, Resources: []string{"crews"}, Verbs: []string{verbGet, verbList}})
	return append(rules, access2...)
}

func (r doorReconciler) reconcileRBAC(ctx context.Context, d door) error {
	name := d.rbacName()
	cr := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, cr, func() error {
		cr.Labels = d.labels()
		cr.Rules = doorClusterRules(d.access())
		return nil
	}); err != nil {
		return err
	}
	crb := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, crb, func() error {
		crb.Labels = d.labels()
		crb.RoleRef = rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: kindClusterRole, Name: name}
		crb.Subjects = []rbacv1.Subject{{Kind: "ServiceAccount", Name: d.name, Namespace: d.namespace}}
		return nil
	}); err != nil {
		return err
	}
	if !d.isMoot() {
		r.deleteLegacyClusterRBAC(ctx, d)
	}
	return nil
}

// deleteClusterRBAC removes the door's cluster-scoped RBAC objects, which no owner reference
// collects because they live outside any namespace.
func (r doorReconciler) deleteClusterRBAC(ctx context.Context, d door) {
	r.deleteClusterRBACNamed(ctx, d.rbacName())
	if !d.isMoot() {
		r.deleteLegacyClusterRBAC(ctx, d)
	}
}

func (r doorReconciler) deleteClusterRBACNamed(ctx context.Context, name string) {
	log := logf.FromContext(ctx)
	if err := r.Delete(ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}); err != nil && !errors.IsNotFound(err) {
		log.Error(err, "Failed to delete ClusterRoleBinding", "name", name)
	}
	if err := r.Delete(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}}); err != nil && !errors.IsNotFound(err) {
		log.Error(err, "Failed to delete ClusterRole", "name", name)
	}
}

// deleteLegacyClusterRBAC deletes the unscoped crew-<crew>-discussion RBAC when its binding grants
// this crew's gateway service account, so a crew of the same name in another namespace keeps its own.
func (r doorReconciler) deleteLegacyClusterRBAC(ctx context.Context, d door) {
	name := crewscope.LegacyClusterRBACName(d.crew.Name)
	crb := &rbacv1.ClusterRoleBinding{}
	if err := r.Get(ctx, types.NamespacedName{Name: name}, crb); err != nil {
		if !errors.IsNotFound(err) {
			logf.FromContext(ctx).V(1).Info("Legacy ClusterRoleBinding not read", "name", name, "error", err.Error())
		}
		return
	}
	if !bindsServiceAccount(crb, d.name, d.namespace) {
		return
	}
	r.deleteClusterRBACNamed(ctx, name)
}

func (r doorReconciler) reconcileDeployment(ctx context.Context, d door) (*appsv1.Deployment, error) {
	log := logf.FromContext(ctx)
	deployment := &appsv1.Deployment{}
	key := types.NamespacedName{Name: d.name, Namespace: d.namespace}
	err := r.Get(ctx, key, deployment)
	if err != nil && !errors.IsNotFound(err) {
		return nil, err
	}

	desired := r.buildDeployment(d)
	r.GatewayTLS.apply(&desired.Spec.Template.Spec, d.name)
	applyAccountBroker(&desired.Spec.Template.Spec, d, r.AccountBrokerURL, r.brokerCAFile())
	applyPersonKey(&desired.Spec.Template.Spec, d)
	applyMootStore(&desired.Spec.Template.Spec, d, r.MemoryStore)
	if err := r.decorate(ctx, d, desired); err != nil {
		return nil, err
	}

	if errors.IsNotFound(err) {
		log.Info("Creating discussion gateway Deployment", "door", d.name, "namespace", d.namespace)
		if err := controllerutil.SetControllerReference(d.owner, desired, r.Scheme); err != nil {
			return nil, err
		}
		if err := r.Create(ctx, desired); err != nil {
			return nil, err
		}
		return desired, nil
	}

	deployment.Spec = desired.Spec
	if err := r.Update(ctx, deployment); err != nil {
		if errors.IsConflict(err) {
			log.V(1).Info("Deployment update conflict, will retry")
			return deployment, nil
		}
		return nil, err
	}
	return deployment, nil
}

// decorate adds to a door's desired Deployment what needs the cluster's state: the credential
// lease, the crews it serves and the fingerprint of the Moot's person key.
func (r doorReconciler) decorate(ctx context.Context, d door, desired *appsv1.Deployment) error {
	if err := r.applyCredentialLease(ctx, d, desired); err != nil {
		return err
	}
	if err := r.annotateDoorCrews(ctx, d, desired); err != nil {
		return err
	}
	return r.annotatePersonKey(ctx, d, desired)
}

// brokerCAFile is the CA file a door verifies the broker against: the CA bundle its own serving
// certificate Secret carries, mounted with the certificate. Empty when the install serves no TLS.
func (r doorReconciler) brokerCAFile() string {
	if r.GatewayTLS == nil {
		return ""
	}
	return gatewayTLSMount + "/" + secretKeyCABundle
}

// gatewayAllowedOriginsEnv holds the browser origins whose pages may read a discussion
// gateway's streams. The chart sets it from discussionGateway.allowedOrigins and the
// operator passes it to every gateway as ALLOWED_ORIGINS; empty sets nothing.
const gatewayAllowedOriginsEnv = "DISCUSSION_GATEWAY_ALLOWED_ORIGINS"

// gatewayEnv is the environment of a door.
func gatewayEnv(natsURL string, d door) []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: envPort, Value: fmt.Sprintf("%d", crewGatewayPort)},
		{Name: "NATS_URL", Value: natsURL},
		{Name: "COORDINATOR_CACHE_TTL", Value: "30s"},
		namespaceEnvVar(),
	}
	origins, rejected := httporigin.Parse(os.Getenv(gatewayAllowedOriginsEnv))
	if len(rejected) > 0 {
		logf.Log.WithName("crew").Info("Ignoring discussionGateway.allowedOrigins entries that are not an exact origin",
			"entries", rejected)
	}
	if len(origins) > 0 {
		env = append(env, corev1.EnvVar{Name: "ALLOWED_ORIGINS", Value: strings.Join(origins, ",")})
	}
	return append(env, gatewayAccessEnv(d, d.access())...)
}

// defaultGatewayResources is what a discussion gateway asks for and may use when nothing sets them.
func defaultGatewayResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("5m"),
			corev1.ResourceMemory: resource.MustParse("48Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse("128Mi"),
		},
	}
}

// containerEnv is everything the door is told: the service, who may ask and how callers are
// known, and the trusted doors with the rule that admits their people.
func (r doorReconciler) containerEnv(natsURL string, d door) []corev1.EnvVar {
	env := gatewayEnv(natsURL, d)
	env = append(env, gatewayIdentityEnv(d.moot)...)
	return append(env, gatewayTrustedHopEnv(d, r.AskerPolicyHosts)...)
}

func (r doorReconciler) buildDeployment(d door) *appsv1.Deployment {
	labels := d.labels()
	natsURL := os.Getenv("NATS_URL")
	// Default resources: measured use is a few MiB at rest and 43MiB at most. There is no CPU
	// limit: the gateway's start-up work is a short burst that a limit only slows.
	resources := d.resources()
	replicas := int32(1)
	nonRoot := true
	noEscalation := false
	user := int64(65534)

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: d.name, Namespace: d.namespace, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: d.name,
					ImagePullSecrets:   r.ConfigCache.GetImagePullSecrets(),
					SecurityContext: &corev1.PodSecurityContext{
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Containers: []corev1.Container{{
						Name:            netpol.ComponentDiscussionGateway,
						Image:           r.ConfigCache.GetDiscussionGatewayImage(),
						ImagePullPolicy: corev1.PullIfNotPresent,
						Ports:           []corev1.ContainerPort{{Name: portNameHTTP, ContainerPort: crewGatewayPort, Protocol: corev1.ProtocolTCP}},
						Env:             gomem.With(r.containerEnv(natsURL, d), resources),
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: &noEscalation,
							ReadOnlyRootFilesystem:   &nonRoot,
							RunAsNonRoot:             &nonRoot,
							RunAsUser:                &user,
							Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{dropAllCapability}},
						},
						LivenessProbe: &corev1.Probe{
							ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(crewGatewayPort)}},
							InitialDelaySeconds: 5, PeriodSeconds: 30,
						},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/ready", Port: intstr.FromInt32(crewGatewayPort)}},
							InitialDelaySeconds: 3, PeriodSeconds: 10,
						},
						Resources: resources,
					}},
				},
			},
		},
	}
	secret, inbox := MootDoorSecretName(), meshcontract.DoorInboxPrefix
	if d.moot == nil {
		secret = CrewSecretName(d.crew.Name, meshcontract.ComponentGateway)
		inbox = crewIdentity(d.namespace, d.crew.Name).InboxPrefix(meshcontract.ComponentGateway)
	}
	applyBusCreds(&dep.Spec.Template.Spec, secret, inbox, netpol.ComponentDiscussionGateway)
	return dep
}

func (r doorReconciler) reconcileService(ctx context.Context, d door) error {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: d.name, Namespace: d.namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		svc.Labels = d.labels()
		ports := []corev1.ServicePort{{
			Name: portNameHTTP, Port: 80, TargetPort: intstr.FromInt32(crewGatewayPort), Protocol: corev1.ProtocolTCP,
		}}
		if r.GatewayTLS != nil {
			ports = append(ports, corev1.ServicePort{
				Name: portNameHTTPS, Port: gatewayTLSServicePort,
				TargetPort: intstr.FromInt32(gatewayTLSPort), Protocol: corev1.ProtocolTCP,
			})
		}
		if d.leases() {
			// The lease port, which the network policy keeps to the namespace's tool gateway.
			ports = append(ports, corev1.ServicePort{
				Name: portNameInternal, Port: netpol.DiscussionGatewayLeasePort,
				TargetPort: intstr.FromInt32(netpol.DiscussionGatewayLeasePort), Protocol: corev1.ProtocolTCP,
			})
		}
		svc.Spec = corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Selector: d.labels(), Ports: ports}
		return controllerutil.SetControllerReference(d.owner, svc, r.Scheme)
	})
	return err
}

// route is one rule of a door's HTTPRoute: a path prefix on the shared Gateway rewritten to the
// door's own API path.
type route struct{ prefix, rewrite string }

// routes are the door's rules: for a crew's own door, the crew's path; for a Moot's door, the
// namespace's discussions (every crew) and its list of crews.
func (d door) routes() []route {
	if d.isMoot() {
		base := "/api/v1/namespaces/" + d.namespace
		return []route{
			{base + "/discussions", "/api/v1/discussions"},
			{base + "/crews", "/api/v1/crews"},
		}
	}
	scope := scopeOf(d.crew)
	return []route{{scope.RoutePathPrefix(), scope.GatewayAPIPath()}}
}

func (r doorReconciler) reconcileHTTPRoute(ctx context.Context, d door) error {
	gatewayName := os.Getenv("GATEWAY_NAME")
	gatewayNamespace := os.Getenv("GATEWAY_NAMESPACE")
	gatewayHostname := os.Getenv("GATEWAY_HOSTNAME")
	if gatewayName == "" || gatewayHostname == "" {
		return nil // Gateway not configured: skip HTTPRoute
	}
	if gatewayNamespace == "" {
		gatewayNamespace = "default"
	}
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	route.SetName(d.name)
	route.SetNamespace(d.namespace)
	route.SetLabels(d.labels())

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, route, func() error {
		rules := make([]interface{}, 0, 2)
		for _, rt := range d.routes() {
			rules = append(rules, httpRouteRule(rt, d.name))
		}
		route.Object["spec"] = map[string]interface{}{
			"parentRefs": []interface{}{map[string]interface{}{jsonKeyName: gatewayName, "namespace": gatewayNamespace}},
			"hostnames":  []interface{}{gatewayHostname},
			"rules":      rules,
		}
		return controllerutil.SetControllerReference(d.owner, route, r.Scheme)
	})
	return err
}

// httpRouteRule is the rule that sends a prefix of the shared Gateway to the door's Service, with
// the prefix rewritten to the door's own API path.
func httpRouteRule(rt route, backend string) map[string]interface{} {
	return map[string]interface{}{
		"matches": []interface{}{map[string]interface{}{
			"path": map[string]interface{}{jsonKeyType: "PathPrefix", "value": rt.prefix},
		}},
		"filters": []interface{}{map[string]interface{}{
			jsonKeyType: "URLRewrite",
			"urlRewrite": map[string]interface{}{
				"path": map[string]interface{}{jsonKeyType: "ReplacePrefixMatch", "replacePrefixMatch": rt.rewrite},
			},
		}},
		"backendRefs": []interface{}{map[string]interface{}{jsonKeyName: backend, "port": int64(80)}},
	}
}

// +kubebuilder:rbac:groups=core,resources=secrets,verbs=delete

// retire removes a crew's own door: its Deployment, Service, ServiceAccount, route, serving
// certificate, network policies and cluster RBAC. A crew runs without one when the namespace's
// Moot serves it, and the Moot's door takes the traffic. Each object is removed only when this
// crew owns it, so an object a person named the same is left alone.
func (r doorReconciler) retire(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	d := crewDoor(crew)
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	objects := []client.Object{
		&appsv1.Deployment{}, &corev1.Service{}, &corev1.ServiceAccount{},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: gatewayTLSSecretName(d.name)}}, route,
	}
	for _, obj := range objects {
		name := d.name
		if obj.GetName() != "" {
			name = obj.GetName()
		}
		if err := r.deleteOwned(ctx, obj, types.NamespacedName{Namespace: d.namespace, Name: name}, crew); err != nil {
			return err
		}
	}
	if r.NetPol != nil {
		if err := r.NetPol.Apply(ctx, crew, crew.Namespace, nil); err != nil {
			return err
		}
	}
	r.deleteClusterRBAC(ctx, d)
	return nil
}

// deleteOwned deletes the object when the owner controls it. A missing object, a missing kind
// (no Gateway API) and an object someone else controls are all fine.
func (r doorReconciler) deleteOwned(ctx context.Context, obj client.Object, key types.NamespacedName, owner client.Object) error {
	if err := r.Get(ctx, key, obj); err != nil {
		if errors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	if !metav1.IsControlledBy(obj, owner) {
		return nil
	}
	if err := r.Delete(ctx, obj); err != nil && !errors.IsNotFound(err) {
		return err
	}
	return nil
}

// annotationDoorCrews carries a fingerprint of the crews a Moot's door serves on its pod template. The door's NATS user
// holds a grant for each of those crews and a connection keeps the grants it connected with, so a changed crew list
// rolls the pod: it then connects with the credential minted for the new list.
const annotationDoorCrews = "kubemoot.ai/door-crews"

// annotateDoorCrews sets the fingerprint on a Moot door's pod template. A crew's own door serves one crew and needs none.
func (r doorReconciler) annotateDoorCrews(ctx context.Context, d door, dep *appsv1.Deployment) error {
	if d.moot == nil {
		return nil
	}
	var crews kubemootv1alpha1.CrewList
	if err := r.List(ctx, &crews, client.InNamespace(d.namespace)); err != nil {
		return err
	}
	if dep.Spec.Template.Annotations == nil {
		dep.Spec.Template.Annotations = map[string]string{}
	}
	dep.Spec.Template.Annotations[annotationDoorCrews] = doorCrewsFingerprint(crews.Items)
	return nil
}

// doorCrewsFingerprint is a short hash of the names of the crews that are not being deleted, in order.
func doorCrewsFingerprint(crews []kubemootv1alpha1.Crew) string {
	names := make([]string, 0, len(crews))
	for i := range crews {
		if crews[i].DeletionTimestamp.IsZero() {
			names = append(names, crews[i].Name)
		}
	}
	sort.Strings(names)
	sum := sha256.Sum256([]byte(strings.Join(names, ",")))
	return hex.EncodeToString(sum[:])[:16]
}
