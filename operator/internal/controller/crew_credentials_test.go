/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

var credNamespaceSeq atomic.Int32

// envText is the plain value of an environment variable, empty when it is not set.
func envText(env []corev1.EnvVar, name string) string {
	v, _ := envValue(env, name)
	return v
}

const (
	credVerifyURL      = "https://api.example.com/mcp"
	credExternalURL    = "http://external:9000"
	credNamespace      = "default"
	credTeamLabel      = "team"
	credKubernetesName = "kubernetes"
	credVerifier       = "oreilly"
	credHashKey        = "install-hash"
)

func tokenVerifier(passToTools bool) kubemootv1alpha1.ServiceTokenVerifier {
	return kubemootv1alpha1.ServiceTokenVerifier{
		Name: credVerifier, VerifyURL: credVerifyURL, VerifyMethod: identity.VerifyMcpInitialize,
		SubjectClaim: "upstream_claims.sub", MaxCacheSeconds: 300, PassToTools: passToTools,
		Authorize: identity.AuthorizeAnyAccepted,
	}
}

func requiredServer(namespace string) *kubemootv1alpha1.MCPServer {
	return &kubemootv1alpha1.MCPServer{
		ObjectMeta: metav1.ObjectMeta{Name: "srv", Namespace: namespace},
		Spec: kubemootv1alpha1.MCPServerSpec{
			ExternalEndpoint: credExternalURL,
			Registry: &kubemootv1alpha1.RegistryConfig{CallerCredential: &kubemootv1alpha1.CallerCredential{
				Mode: kubemootv1alpha1.CallerCredentialRequired, Verifier: credVerifier,
				OnForbidden: []string{"https://fallback.example.com/mcp"}, RelayContext: true, AccountName: "Example",
			}},
		},
	}
}

var _ = Describe("Each person's own access: operator wiring", func() {
	var ns string

	create := func(obj client.Object) {
		GinkgoHelper()
		Expect(k8sClient.Create(ctx, obj)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, obj) })
	}

	crewOf := func(name string) *kubemootv1alpha1.Crew {
		return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	}
	// mootOf is the namespace's Moot, whose door declares the access.
	mootOf := func(access *kubemootv1alpha1.DiscussionAccess) *kubemootv1alpha1.Moot {
		return &kubemootv1alpha1.Moot{
			ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: ns},
			Spec:       kubemootv1alpha1.MootSpec{Door: &kubemootv1alpha1.MootDoor{Access: access}},
		}
	}
	tokenAccess := func(passToTools bool) *kubemootv1alpha1.DiscussionAccess {
		return &kubemootv1alpha1.DiscussionAccess{
			ServiceTokens:    []kubemootv1alpha1.ServiceTokenVerifier{tokenVerifier(passToTools)},
			HashKeySecretRef: &kubemootv1alpha1.HashKeySecretRef{Name: credHashKey},
		}
	}
	gatewayOf := func(name string) *kubemootv1alpha1.MCPGateway {
		return &kubemootv1alpha1.MCPGateway{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	}
	netPolSync := func() *NetPolicySync {
		return &NetPolicySync{Client: k8sClient, Scheme: k8sClient.Scheme(), Config: netpol.Config{
			Enabled: true, Ingress: true, Cilium: netpol.CiliumOff, OperatorNamespace: defaultOperatorNamespace}}
	}
	crewReconciler := func() *CrewReconciler {
		return &CrewReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache(), NetPol: netPolSync()}
	}
	mootReconciler := func() *MootReconciler {
		return &MootReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache(), NetPol: netPolSync()}
	}
	gatewayReconciler := func() *MCPGatewayReconciler {
		return &MCPGatewayReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache()}
	}
	// doorDeployment is the Moot's door Deployment, as the operator reconciles it.
	doorDeployment := func(r *MootReconciler, moot *kubemootv1alpha1.Moot) *appsv1.Deployment {
		GinkgoHelper()
		d, err := r.doors().reconcileDeployment(ctx, mootDoor(moot))
		Expect(err).NotTo(HaveOccurred())
		return d
	}
	envOf := func(d *appsv1.Deployment) []corev1.EnvVar { return d.Spec.Template.Spec.Containers[0].Env }

	BeforeEach(func() {
		ns = fmt.Sprintf("cred-%d", credNamespaceSeq.Add(1))
		create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
	})

	Context("a namespace with no Moot", func() {
		It("renders the crew's own gateway as it always did", func() {
			crew := crewOf("plain")
			create(crew)
			r := crewReconciler()
			d, err := r.reconcileDeployment(ctx, crew)
			Expect(err).NotTo(HaveOccurred())
			Expect(r.reconcileService(ctx, crew)).To(Succeed())
			Expect(r.reconcileNetworkPolicies(ctx, crew, nil)).To(Succeed())

			Expect(d.Spec.Template.Labels).NotTo(HaveKey(netpol.LabelCredentialLease))
			Expect(d.Spec.Template.Spec.Containers[0].Ports).To(HaveLen(1))
			for _, name := range []string{identity.EnvServiceTokens, identity.EnvHashKey, envAccessBrokerSubject, envInternalPort} {
				Expect(envNamed(envOf(d), name)).To(BeEmpty(), name)
			}
			svc := &corev1.Service{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "plain-discussion"}, svc)).To(Succeed())
			Expect(svc.Spec.Ports).To(HaveLen(1))
			policies := &networkingv1.NetworkPolicyList{}
			Expect(k8sClient.List(ctx, policies, client.InNamespace(ns))).To(Succeed())
			for _, p := range policies.Items {
				Expect(p.Name).NotTo(ContainSubstring("lease"))
			}
		})

		It("is not changed by a tool server that sets no caller credential", func() {
			moot := mootOf(&kubemootv1alpha1.DiscussionAccess{})
			create(moot)
			server := &kubemootv1alpha1.MCPServer{
				ObjectMeta: metav1.ObjectMeta{Name: "srv", Namespace: ns},
				Spec:       kubemootv1alpha1.MCPServerSpec{ExternalEndpoint: credExternalURL},
			}
			create(server)
			Expect(requiredCallerCredential(server)).To(BeFalse())
			Expect(callerCredentialPayload(server)).To(BeNil())
			Expect(reconcileCallerCredentials(ctx, k8sClient, moot)).To(Succeed())
			Expect(meta.FindStatusCondition(moot.Status.Conditions, conditionTypeCallerCredentials)).To(BeNil())
		})
	})

	Context("a server in mode Off", func() {
		offServer := func(relay bool) *kubemootv1alpha1.MCPServer {
			return &kubemootv1alpha1.MCPServer{Spec: kubemootv1alpha1.MCPServerSpec{
				Registry: &kubemootv1alpha1.RegistryConfig{CallerCredential: &kubemootv1alpha1.CallerCredential{
					Mode: kubemootv1alpha1.CallerCredentialOff, RelayContext: relay, Verifier: "ignored",
				}}}}
		}

		It("registers only the mode and relayContext when relayContext is set", func() {
			got := callerCredentialPayload(offServer(true))
			Expect(got).To(HaveLen(2))
			Expect(got).To(HaveKeyWithValue("mode", "Off"))
			Expect(got).To(HaveKeyWithValue("relayContext", true))
		})

		It("registers nothing when relayContext is not set", func() {
			Expect(callerCredentialPayload(offServer(false))).To(BeNil())
		})
	})

	Context("a Moot with a service token verifier", func() {
		It("renders the verifier list and the hash key from the Secret into the gateway", func() {
			moot := mootOf(tokenAccess(false))
			create(moot)
			d := doorDeployment(mootReconciler(), moot)

			raw, ok := envValue(envOf(d), identity.EnvServiceTokens)
			Expect(ok).To(BeTrue())
			parsed, err := identity.ParseServiceTokens(raw)
			Expect(err).NotTo(HaveOccurred(), "the gateway must accept what the operator wrote")
			Expect(parsed).To(HaveLen(1))
			Expect(parsed[0].Name).To(Equal(credVerifier))
			Expect(parsed[0].SubjectClaim).To(Equal("upstream_claims.sub"))
			Expect(parsed[0].PassToTools).To(BeFalse())

			hash := envNamed(envOf(d), identity.EnvHashKey)
			Expect(hash).To(HaveLen(1))
			Expect(hash[0].Value).To(BeEmpty(), "the key is never written into the Deployment")
			ref := hash[0].ValueFrom.SecretKeyRef
			Expect(ref.Name).To(Equal(credHashKey))
			Expect(ref.Key).To(Equal("hash-key"), "the key's default")
			Expect(envText(envOf(d), identity.EnvEnforce)).To(Equal(valueTrue))

			By("keeping no lease port and no lease label while no verifier passes tokens")
			Expect(d.Spec.Template.Labels).NotTo(HaveKey(netpol.LabelCredentialLease))
			Expect(envNamed(envOf(d), envAccessBrokerSubject)).To(BeEmpty())
		})

		It("reads the hash key from the key the Moot names", func() {
			access := tokenAccess(false)
			access.HashKeySecretRef.Key = "custom"
			moot := mootOf(access)
			create(moot)
			hash := envNamed(envOf(doorDeployment(mootReconciler(), moot)), identity.EnvHashKey)
			Expect(hash[0].ValueFrom.SecretKeyRef.Key).To(Equal("custom"))
		})

		It("reports the Authentication condition with reason Required", func() {
			moot := mootOf(tokenAccess(false))
			reconcileAuthentication(moot, nil)
			c := meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication)
			Expect(c).NotTo(BeNil())
			Expect(c.Status).To(Equal(metav1.ConditionTrue))
			Expect(c.Reason).To(Equal(reasonRequired))
			Expect(c.Message).To(ContainSubstring(credVerifier))
		})
	})

	Context("a Moot whose verifier passes tokens to tools", func() {
		It("names the tool gateway's ServiceAccount, opens the lease port, and admits only that gateway to it", func() {
			moot := mootOf(tokenAccess(true))
			create(moot)
			create(gatewayOf("tools"))
			r := mootReconciler()
			d := doorDeployment(r, moot)

			Expect(envText(envOf(d), envAccessBrokerSubject)).To(Equal("system:serviceaccount:" + ns + ":tools-credential-broker"))
			Expect(envText(envOf(d), envInternalPort)).To(Equal("8081"))
			Expect(d.Spec.Template.Labels).To(HaveKeyWithValue(netpol.LabelCredentialLease, valueTrue))
			Expect(d.Spec.Selector.MatchLabels).NotTo(HaveKey(netpol.LabelCredentialLease), "the selector is immutable")
			Expect(d.Spec.Template.Spec.Containers[0].Ports).To(ContainElement(
				corev1.ContainerPort{Name: portNameInternal, ContainerPort: 8081, Protocol: corev1.ProtocolTCP}))

			Expect(r.doors().reconcileService(ctx, mootDoor(moot))).To(Succeed())
			svc := &corev1.Service{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: mootDoorGatewayName}, svc)).To(Succeed())
			Expect(svc.Spec.Ports).To(HaveLen(2))
			Expect(svc.Spec.Ports[1].Port).To(Equal(int32(8081)))

			Expect(r.doors().reconcileNetworkPolicies(ctx, mootDoor(moot))).To(Succeed())
			p := &networkingv1.NetworkPolicy{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "km-moot-door-gateway-lease"}, p)).To(Succeed())
			Expect(p.Spec.PodSelector.MatchLabels).To(HaveKeyWithValue(netpol.LabelMoot, netpol.MootDoorValue))
			Expect(p.Spec.Ingress[0].From).To(HaveLen(1))
			Expect(p.Spec.Ingress[0].From[0].PodSelector.MatchLabels).To(
				Equal(map[string]string{"app.kubernetes.io/component": netpol.ComponentMCPGateway}))
			Expect(p.Spec.Ingress[0].Ports[0].Port.IntVal).To(Equal(int32(8081)))
			Expect(p.Spec.Ingress[1].Ports[0].Port.IntVal).To(Equal(int32(8080)))
		})

		It("leaves the lease listener off when the namespace has no single tool gateway", func() {
			moot := mootOf(tokenAccess(true))
			create(moot)
			Expect(envNamed(envOf(doorDeployment(mootReconciler(), moot)), envAccessBrokerSubject)).To(BeEmpty())
			create(gatewayOf("tools-a"))
			create(gatewayOf("tools-b"))
			Expect(envNamed(envOf(doorDeployment(mootReconciler(), moot)), envAccessBrokerSubject)).To(BeEmpty())
		})

		It("lets a gateway that verifies no Kubernetes token still check the tool gateway's token", func() {
			access := tokenAccess(true)
			off := false
			access.TokenReview = &off
			rules := gatewayAccessRules(access)
			Expect(rules).To(HaveLen(1))
			Expect(rules[0].Resources).To(Equal([]string{"tokenreviews"}))
			Expect(gatewayAccessRules(tokenAccess(false))).To(HaveLen(2), "the default is unchanged")
		})

		It("removes the lease policy when the Moot stops passing tokens", func() {
			moot := mootOf(tokenAccess(true))
			create(moot)
			r := mootReconciler()
			Expect(r.doors().reconcileNetworkPolicies(ctx, mootDoor(moot))).To(Succeed())
			name := types.NamespacedName{Namespace: ns, Name: "km-moot-door-gateway-lease"}
			Expect(k8sClient.Get(ctx, name, &networkingv1.NetworkPolicy{})).To(Succeed())
			moot.Spec.Door.Access.ServiceTokens[0].PassToTools = false
			Expect(r.doors().reconcileNetworkPolicies(ctx, mootDoor(moot))).To(Succeed())
			Expect(errors.IsNotFound(k8sClient.Get(ctx, name, &networkingv1.NetworkPolicy{}))).To(BeTrue())
		})
	})

	Context("the CallerCredentials condition", func() {
		condition := func(moot *kubemootv1alpha1.Moot) *metav1.Condition {
			GinkgoHelper()
			Expect(reconcileCallerCredentials(ctx, k8sClient, moot)).To(Succeed())
			return meta.FindStatusCondition(moot.Status.Conditions, conditionTypeCallerCredentials)
		}

		It("is False when a server needs the person's token and no verifier passes it", func() {
			crew := mootOf(tokenAccess(false))
			create(crew)
			create(requiredServer(ns))
			c := condition(crew)
			Expect(c).NotTo(BeNil())
			Expect(c.Status).To(Equal(metav1.ConditionFalse))
			Expect(c.Reason).To(Equal(reasonNoTokenPassingVerifier))
			Expect(c.Message).To(ContainSubstring("passToTools"))
		})

		It("is False when the server names a verifier the Moot does not have", func() {
			crew := mootOf(tokenAccess(true))
			create(crew)
			server := requiredServer(ns)
			server.Spec.Registry.CallerCredential.Verifier = testMismatchName
			create(server)
			Expect(condition(crew).Reason).To(Equal(reasonUnknownVerifier))
		})

		It("is False with no single tool gateway to lease", func() {
			crew := mootOf(tokenAccess(true))
			create(crew)
			create(requiredServer(ns))
			Expect(condition(crew).Reason).To(Equal(reasonNoSingleToolGateway))
		})

		It("ignores a Required server that no tool gateway of the namespace fronts", func() {
			crew := mootOf(tokenAccess(true))
			create(crew)
			gw := gatewayOf("tools")
			gw.Spec.MCPServerSelector = &metav1.LabelSelector{MatchLabels: map[string]string{credTeamLabel: "a"}}
			create(gw)
			create(requiredServer(ns))
			Expect(condition(crew)).To(BeNil())
		})

		It("is True when the pieces are there, and gone when the server is", func() {
			crew := mootOf(tokenAccess(true))
			create(crew)
			create(gatewayOf("tools"))
			server := requiredServer(ns)
			create(server)
			c := condition(crew)
			Expect(c.Status).To(Equal(metav1.ConditionTrue))
			Expect(c.Reason).To(Equal(reasonCallerCredentialsReady))
			Expect(k8sClient.Delete(ctx, server)).To(Succeed())
			Expect(condition(crew)).To(BeNil())
		})
	})

	Context("the tool gateway", func() {
		deployment := func(gw *kubemootv1alpha1.MCPGateway) *appsv1.Deployment {
			GinkgoHelper()
			r := gatewayReconciler()
			d := r.buildDeployment(gw)
			Expect(r.applyCredentialBroker(ctx, gw, d)).To(Succeed())
			return d
		}
		brokerAccount := func(name string) error {
			return k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, &corev1.ServiceAccount{})
		}

		It("is unchanged when no server it fronts needs the person's token", func() {
			gw := gatewayOf("tools")
			create(gw)
			create(mootOf(tokenAccess(true)))
			r := gatewayReconciler()
			plain := r.buildDeployment(gw)
			Expect(deployment(gw).Spec).To(Equal(plain.Spec))
			Expect(errors.IsNotFound(brokerAccount("tools-credential-broker"))).To(BeTrue())
		})

		It("runs as its own account with a projected token for the broker and the broker's address", func() {
			gw := gatewayOf("tools")
			create(gw)
			create(mootOf(tokenAccess(true)))
			create(requiredServer(ns))
			d := deployment(gw)

			Expect(d.Spec.Template.Spec.ServiceAccountName).To(Equal("tools-credential-broker"))
			Expect(brokerAccount("tools-credential-broker")).To(Succeed())
			Expect(d.Spec.Template.Spec.Volumes).To(HaveLen(1))
			src := d.Spec.Template.Spec.Volumes[0].Projected.Sources[0].ServiceAccountToken
			Expect(src.Audience).To(Equal("kubemoot-credential-broker"))
			Expect(src.Path).To(Equal("token"))
			c := d.Spec.Template.Spec.Containers[0]
			Expect(c.VolumeMounts).To(ContainElement(corev1.VolumeMount{
				Name: credentialBrokerVolume, MountPath: "/var/run/secrets/kubemoot/credential-broker", ReadOnly: true}))
			Expect(envText(c.Env, envCredentialBroker)).To(Equal("http://moot-door." + ns + ".svc:8081"))
		})

		It("sets no broker address when the Moot keeps no tokens", func() {
			gw := gatewayOf("tools")
			create(gw)
			create(mootOf(tokenAccess(false)))
			create(requiredServer(ns))
			Expect(envNamed(deployment(gw).Spec.Template.Spec.Containers[0].Env, envCredentialBroker)).To(BeEmpty())
		})

		It("removes its account when no server needs the token any more", func() {
			gw := gatewayOf("tools")
			create(gw)
			server := requiredServer(ns)
			create(server)
			deployment(gw)
			Expect(brokerAccount("tools-credential-broker")).To(Succeed())
			Expect(k8sClient.Delete(ctx, server)).To(Succeed())
			deployment(gw)
			Expect(errors.IsNotFound(brokerAccount("tools-credential-broker"))).To(BeTrue())
		})

		It("passes callerCredential through the registration, and for a server in mode Off only when it relays the ids", func() {
			server := requiredServer(ns)
			payload := gatewayReconciler().buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, server)
			Expect(payload["callerCredential"]).To(Equal(map[string]interface{}{
				"mode": "Required", "verifier": credVerifier, "relayContext": true,
				"accountName": "Example", "onForbidden": []string{"https://fallback.example.com/mcp"},
			}))
			server.Spec.Registry.CallerCredential.Mode = kubemootv1alpha1.CallerCredentialOff
			payload = gatewayReconciler().buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, server)
			Expect(payload["callerCredential"]).To(Equal(map[string]interface{}{"mode": "Off", "relayContext": true}))
			server.Spec.Registry.CallerCredential.RelayContext = false
			payload = gatewayReconciler().buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, server)
			Expect(payload).NotTo(HaveKey("callerCredential"))
		})
	})
})
