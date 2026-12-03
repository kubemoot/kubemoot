package liaison

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// k8sGateways verifies a door's ServiceAccount against the cluster: it is the door's name, and
// the namespace's Moot controls it (the operator makes it so), so a name copied into a
// ServiceAccount someone else created does not pass.
type k8sGateways struct{ reader client.Reader }

// NewGatewayVerifier returns a verifier that reads the Moot and the ServiceAccount with reader.
func NewGatewayVerifier(reader client.Reader) GatewayVerifier { return &k8sGateways{reader: reader} }

// Verify implements GatewayVerifier.
func (g *k8sGateways) Verify(ctx context.Context, namespace, serviceAccount string) (bool, error) {
	if serviceAccount != DoorServiceAccount {
		return false, nil
	}
	sa := &corev1.ServiceAccount{}
	if err := g.reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: serviceAccount}, sa); err != nil {
		return false, notFoundIsNo(err)
	}
	owner := metav1.GetControllerOf(sa)
	if owner == nil || owner.Kind != "Moot" || owner.APIVersion != kubemootv1alpha1.GroupVersion.String() {
		return false, nil
	}
	found := &kubemootv1alpha1.Moot{}
	if err := g.reader.Get(ctx, types.NamespacedName{Name: owner.Name}, found); err != nil {
		return false, notFoundIsNo(err)
	}
	// The Moot that made the door is the one that owns this namespace, and is the same object.
	return found.UID == owner.UID && found.Status.Namespace == namespace, nil
}

// notFoundIsNo turns "not there" into a plain no and any other failure into an error.
func notFoundIsNo(err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return fmt.Errorf("reading the cluster: %w", err)
}
