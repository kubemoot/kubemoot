package controller

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// conditionTypeProjectedToken says whether a server that asks for a projected ServiceAccount token
	// gets one delivered with each call.
	conditionTypeProjectedToken = "ProjectedToken"
	// reasonTokenNotYetWired is the reason while the MCP gateway does not present the calling crew's token.
	reasonTokenNotYetWired  = "NotYetWired"
	messageTokenNotYetWired = "registry.projectedToken is accepted and kept, but the MCP gateway does not " +
		"yet present a calling crew's projected token to the server, so calls carry none"
)

// reportProjectedToken says plainly what the operator does with registry.projectedToken: the
// field is validated and stored, and the token's delivery is not wired, so the condition is False and the
// condition is removed when the server asks for no token. Nothing claims a token is sent that is not.
func reportProjectedToken(server *kubemootv1alpha1.MCPServer) {
	if server.Spec.Registry == nil || server.Spec.Registry.ProjectedToken == nil {
		meta.RemoveStatusCondition(&server.Status.Conditions, conditionTypeProjectedToken)
		return
	}
	meta.SetStatusCondition(&server.Status.Conditions, metav1.Condition{
		Type: conditionTypeProjectedToken, Status: metav1.ConditionFalse,
		Reason: reasonTokenNotYetWired, Message: messageTokenNotYetWired,
		ObservedGeneration: server.Generation,
	})
}
