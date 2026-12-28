package controller

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// An MCPServer with isolatedExecution has two keys, each a Secret the operator makes and the server owns.
// The runner key is what the server proves itself to the runner with. The caller key is what a caller of
// the server's MCP endpoint presents: the tool gateway and the server's tool indexer. A program has
// neither: the runner holds only the first, out of the program's reach.

// channelKeysAnnotation on the pod template is a hash of the keys, so a new key rolls the pod and the two
// containers cannot disagree.
const channelKeysAnnotation = "kubemoot.ai/channel-keys-hash"

func runnerKeyName(mcpServer *kubemootv1alpha1.MCPServer) string {
	return boundedName(mcpServer.Name + runnerKeySuffix)
}

func callerKeyName(mcpServer *kubemootv1alpha1.MCPServer) string {
	return boundedName(mcpServer.Name + callerKeySuffix)
}

// ensureChannelKeys makes the key Secrets that are missing and returns the hash of both, empty for a
// server that has one container. Secrets and not literal values: code that may read pods must not learn a
// key from the pod's spec.
func (r *MCPServerReconciler) ensureChannelKeys(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) (string, error) {
	if !isolatesExecution(mcpServer) {
		return "", nil
	}
	hash := sha256.New()
	for _, key := range []struct{ name, field string }{
		{runnerKeyName(mcpServer), runnerKeyField}, {callerKeyName(mcpServer), secretKeyBearerToken},
	} {
		value, err := r.ensureKeySecret(ctx, mcpServer, key.name, key.field)
		if err != nil {
			return "", err
		}
		hash.Write(value)
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))[:16], nil
}

// ensureKeySecret returns the key in the Secret name, making the Secret when there is none. A Secret of
// that name that the server does not own is refused: its content would be sent to the tool gateway.
func (r *MCPServerReconciler) ensureKeySecret(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer,
	name, field string) ([]byte, error) {
	found := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Namespace: mcpServer.Namespace, Name: name}, found)
	if err == nil {
		if !metav1.IsControlledBy(found, mcpServer) {
			return nil, fmt.Errorf("the Secret %s exists and is not this MCPServer's; delete it", name)
		}
		return found.Data[field], nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	secret, err := r.newKeySecret(mcpServer, name, field)
	if err != nil {
		return nil, err
	}
	// Another reconcile may have made it; the next one reads that key.
	if err := r.Create(ctx, secret); err != nil {
		return nil, fmt.Errorf("create the key Secret %s: %w", name, err)
	}
	return secret.Data[field], nil
}

func (r *MCPServerReconciler) newKeySecret(mcpServer *kubemootv1alpha1.MCPServer, name, field string) (*corev1.Secret, error) {
	random := make([]byte, channelKeyBytes)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("make the key %s: %w", name, err)
	}
	immutable := true
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: mcpServer.Namespace, Labels: mcpServerPodLabels(mcpServer)},
		Immutable:  &immutable,
		Data:       map[string][]byte{field: []byte(hex.EncodeToString(random))},
	}
	return secret, controllerutil.SetControllerReference(mcpServer, secret, r.Scheme)
}

// setChannelKeysHash writes the hash on the deployment's pod template.
func setChannelKeysHash(deployment *appsv1.Deployment, hash string) {
	if hash == "" {
		return
	}
	template := &deployment.Spec.Template
	if template.Annotations == nil {
		template.Annotations = map[string]string{}
	}
	template.Annotations[channelKeysAnnotation] = hash
}
