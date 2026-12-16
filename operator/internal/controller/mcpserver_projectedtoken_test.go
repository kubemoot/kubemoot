package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func serverWithToken(token *kubemootv1alpha1.ProjectedTokenSource) *kubemootv1alpha1.MCPServer {
	s := &kubemootv1alpha1.MCPServer{}
	s.Spec.Registry = &kubemootv1alpha1.RegistryConfig{ProjectedToken: token}
	return s
}

func TestAServerThatAsksForAProjectedTokenSaysItIsNotYetWired(t *testing.T) {
	s := serverWithToken(&kubemootv1alpha1.ProjectedTokenSource{Audience: "kubemoot-peers/ns"})
	reportProjectedToken(s)
	c := meta.FindStatusCondition(s.Status.Conditions, conditionTypeProjectedToken)
	if c == nil || c.Status != "False" || c.Reason != reasonTokenNotYetWired {
		t.Fatalf("condition %+v", c)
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
