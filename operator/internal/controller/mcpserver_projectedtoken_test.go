package controller

import (
	"context"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func serverWithToken(token *kubemootv1alpha1.ProjectedTokenSource) *kubemootv1alpha1.MCPServer {
	s := &kubemootv1alpha1.MCPServer{}
	s.Spec.Registry = &kubemootv1alpha1.RegistryConfig{ProjectedToken: token}
	return s
}

func TestAServerThatAsksForAProjectedTokenSaysItIsWired(t *testing.T) {
	s := serverWithToken(&kubemootv1alpha1.ProjectedTokenSource{Audience: "kubemoot-peers/ns"})
	reportProjectedToken(s)
	c := meta.FindStatusCondition(s.Status.Conditions, conditionTypeProjectedToken)
	if c == nil || c.Status != "True" || c.Reason != reasonTokenWired || !strings.Contains(c.Message, "kubemoot-peers/ns") {
		t.Fatalf("condition %+v", c)
	}
}

func TestTheNamespacesAgentsAreProjectedTheTokenOfTheFirstServerThatAsksForOne(t *testing.T) {
	named := func(name, audience string) *kubemootv1alpha1.MCPServer {
		s := serverWithToken(&kubemootv1alpha1.ProjectedTokenSource{Audience: audience})
		s.Name, s.Namespace = name, "ns"
		return s
	}
	plain := serverWithToken(nil)
	plain.Name, plain.Namespace = "plain", "ns"
	elsewhere := named("a-elsewhere", "kubemoot-peers/other")
	elsewhere.Namespace = "other"
	gone := named("a-gone", "kubemoot-peers/gone")
	now := metav1.Now()
	gone.DeletionTimestamp, gone.Finalizers = &now, []string{"x"}
	sch := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(sch); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(sch).
		WithObjects(plain, named("z-last", "kubemoot-peers/z"), named("m-first", "kubemoot-peers/ns"), elsewhere, gone).Build()

	got, err := peerTokenOf(context.Background(), c, "ns")
	if err != nil || got == nil || got.Audience != "kubemoot-peers/ns" {
		t.Fatalf("%+v %v", got, err)
	}
	none, err := peerTokenOf(context.Background(), c, "empty")
	if err != nil || none != nil {
		t.Fatalf("a namespace with no such server: %+v %v", none, err)
	}
}

func TestAPeerTokenIsProjectedForItsAudienceAndLifetime(t *testing.T) {
	seconds := int64(900)
	volume, mount := peerTokenWiring(&kubemootv1alpha1.ProjectedTokenSource{Audience: "kubemoot-peers/ns", ExpirationSeconds: &seconds})
	token := volume.Projected.Sources[0].ServiceAccountToken
	if token.Audience != "kubemoot-peers/ns" || *token.ExpirationSeconds != 900 || token.Path != peerTokenName {
		t.Fatalf("%+v", token)
	}
	if mount.MountPath != peerTokenDir || !mount.ReadOnly || mount.Name != volume.Name {
		t.Fatalf("%+v", mount)
	}
	def, _ := peerTokenWiring(&kubemootv1alpha1.ProjectedTokenSource{Audience: "a"})
	if *def.Projected.Sources[0].ServiceAccountToken.ExpirationSeconds != 3600 {
		t.Fatal("the default lifetime is an hour")
	}
}

func TestTheGatewayIsToldWhichServersTakeTheCrewsToken(t *testing.T) {
	r := &MCPGatewayReconciler{}
	with := serverWithToken(&kubemootv1alpha1.ProjectedTokenSource{Audience: "kubemoot-peers/ns"})
	if got := r.buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, with)["crewToken"]; got != true {
		t.Fatalf("crewToken %v", got)
	}
	if _, ok := r.buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, serverWithToken(nil))["crewToken"]; ok {
		t.Fatal("a server that asks for none is registered with the flag")
	}
	if _, ok := r.buildRegistrationPayload(kubemootv1alpha1.ImplementationContextForge, with)["crewToken"]; ok {
		t.Fatal("another gateway implementation was sent the flag")
	}
}

func TestAServerThatAsksForNoTokenCarriesNoCondition(t *testing.T) {
	for name, s := range map[string]*kubemootv1alpha1.MCPServer{
		"no registry":     {},
		"no token source": serverWithToken(nil),
	} {
		reportProjectedToken(s)
		if meta.FindStatusCondition(s.Status.Conditions, conditionTypeProjectedToken) != nil {
			t.Errorf("%s has the condition", name)
		}
	}
	s := serverWithToken(&kubemootv1alpha1.ProjectedTokenSource{Audience: "a"})
	reportProjectedToken(s)
	s.Spec.Registry.ProjectedToken = nil
	reportProjectedToken(s)
	if meta.FindStatusCondition(s.Status.Conditions, conditionTypeProjectedToken) != nil {
		t.Error("a token source taken away left its condition")
	}
}
