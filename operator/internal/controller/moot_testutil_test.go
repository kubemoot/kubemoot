package controller

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// mootIn is the Moot that owns namespace ns in a test: named after it (pattern *) and with the
// namespace already recorded in its status, as the Moot controller records it.
func mootIn(ns string) *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{Name: ns},
		Status:     kubemootv1alpha1.MootStatus{Namespace: ns},
	}
}

// adoptingMoot is a cluster-scoped Moot named after namespace ns, which already exists, that adopts it:
// the shape an envtest Moot takes when the Moot controller must find its namespace.
func adoptingMoot(ns string, spec kubemootv1alpha1.MootSpec) *kubemootv1alpha1.Moot {
	spec.AdoptNamespace = true
	return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: ns}, Spec: spec}
}
