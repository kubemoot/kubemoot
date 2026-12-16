package controller

import (
	"context"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// conditionTypeProjectedToken says whether a server that asks for a projected ServiceAccount token
	// gets one delivered with each call.
	conditionTypeProjectedToken = "ProjectedToken"
	// reasonTokenWired is the reason while the namespace's agents hold the token and the gateway presents it.
	reasonTokenWired = "Wired"

	// peerTokenDir and peerTokenName are where an agent finds the token it presents for calls between crews:
	// a projected ServiceAccount token bound to the audience of an MCPServer that takes one.
	peerTokenDir  = "/var/run/secrets/kubemoot-peers"
	peerTokenName = "token"
	peerTokenFile = peerTokenDir + "/" + peerTokenName
	// peerTokenVolume is the projected volume of the token.
	peerTokenVolume = "crew-peer-token"
	// envPeerTokenFile names the token file for the agent runtime.
	envPeerTokenFile = "KUBEMOOT_GATEWAY_PEER_TOKEN_FILE"
)

// reportProjectedToken says what the operator does with registry.projectedToken: the namespace's agents are
// projected a token bound to the audience, and the MCP gateway presents it on a call to this server. The
// condition is removed when the server asks for no token.
func reportProjectedToken(server *kubemootv1alpha1.MCPServer) {
	if server.Spec.Registry == nil || server.Spec.Registry.ProjectedToken == nil {
		meta.RemoveStatusCondition(&server.Status.Conditions, conditionTypeProjectedToken)
		return
	}
	source := server.Spec.Registry.ProjectedToken
	meta.SetStatusCondition(&server.Status.Conditions, metav1.Condition{
		Type: conditionTypeProjectedToken, Status: metav1.ConditionTrue, Reason: reasonTokenWired,
		Message: fmt.Sprintf("the namespace's agents are given a ServiceAccount token bound to the audience %q, "+
			"and the MCP gateway presents it on a call to this server", source.Audience),
		ObservedGeneration: server.Generation,
	})
}

// peerTokenOf is the token source the namespace's agents are projected: that of the first MCPServer, by name,
// that asks for one. An agent holds one such token, so servers that name another audience do not get theirs
// until they name this one.
func peerTokenOf(ctx context.Context, c client.Reader, namespace string) (*kubemootv1alpha1.ProjectedTokenSource, error) {
	servers := &kubemootv1alpha1.MCPServerList{}
	if err := c.List(ctx, servers, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	var asking []kubemootv1alpha1.MCPServer
	for i := range servers.Items {
		s := &servers.Items[i]
		if s.DeletionTimestamp.IsZero() && s.Spec.Registry != nil && s.Spec.Registry.ProjectedToken != nil {
			asking = append(asking, *s)
		}
	}
	if len(asking) == 0 {
		return nil, nil
	}
	sort.Slice(asking, func(i, j int) bool { return asking[i].Name < asking[j].Name })
	return asking[0].Spec.Registry.ProjectedToken, nil
}

// peerTokenSource is the token source the namespace's agents are projected, or nil when none is asked for or the
// servers could not be listed (the agent then runs without it, as it did before the field existed, and the next
// reconcile corrects it).
func (r *AgentReconciler) peerTokenSource(ctx context.Context, namespace string) *kubemootv1alpha1.ProjectedTokenSource {
	source, err := peerTokenOf(ctx, r.Client, namespace)
	if err != nil {
		logf.FromContext(ctx).V(1).Info("list MCPServers failed; agent will run without a peer token",
			"namespace", namespace, "err", err)
		return nil
	}
	return source
}

// peerTokenWiring is the volume and mount that give an agent the token it presents for calls between crews.
func peerTokenWiring(source *kubemootv1alpha1.ProjectedTokenSource) (corev1.Volume, corev1.VolumeMount) {
	seconds := int64(3600)
	if source.ExpirationSeconds != nil {
		seconds = *source.ExpirationSeconds
	}
	return corev1.Volume{
			Name: peerTokenVolume,
			VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
					Audience: source.Audience, ExpirationSeconds: &seconds, Path: peerTokenName,
				}}},
			}},
		},
		corev1.VolumeMount{Name: peerTokenVolume, MountPath: peerTokenDir, ReadOnly: true}
}
