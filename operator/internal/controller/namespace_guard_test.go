package controller

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	testKubeSystemNS = "kube-system"
	testDefaultNS    = "default"
)

func nsWith(name string, labels map[string]string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func TestSystemNamespacesAreProtected(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testKubemoot)
	for _, name := range []string{testKubeSystemNS, "kube-public", "kube-node-lease", testDefaultNS, testKubemoot} {
		if !isProtectedNamespace(name) {
			t.Fatalf("%s must be protected", name)
		}
	}
}

func TestIsProtectedNamespaceFollowsOperatorNamespace(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", "moot-system")
	if !isProtectedNamespace("moot-system") {
		t.Fatal("operator namespace must be protected")
	}
	if isProtectedNamespace(testKubemoot) {
		t.Fatal("only the configured operator namespace is protected besides the system namespaces")
	}
}
