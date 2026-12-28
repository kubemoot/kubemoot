package controller

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
)

// isolatedEgress gives a pod that runs agent-written programs an egress policy whatever the chart's
// egress mode: a program shares the pod's network, and the tool gateway would take its call and add the
// server's caller key. The workload is restricted as in Declared mode: what spec.egress declares and,
// with clusterAccess, the Kubernetes API server, plus DNS when anything is declared. A server that
// declares nothing reaches nothing. Nothing else is added: the
// server itself connects only to the runner, over loopback. It holds with SANDBOX_CONFINEMENT=off too,
// where the programs run in the server's own container.
func isolatedEgress(mcpServer *kubemootv1alpha1.MCPServer, cfg *netpol.Config, workload *netpol.Workload) {
	if mcpServer.Spec.IsolatedExecution == nil {
		return
	}
	rules := &kubemootv1alpha1.EgressRules{}
	if workload.Rules != nil {
		rules = workload.Rules.DeepCopy()
	}
	rules.APIServer = rules.APIServer || mcpServer.Spec.IsolatedExecution.ClusterAccess
	workload.Rules = rules
	workload.DenyWhenUndeclared = true
	cfg.Egress = netpol.EgressDeclared
}

// reconcileNetworkPoliciesAt applies the server's policies at one of the two places a reconcile offers:
// before the Deployment for a server with isolatedExecution, after it for any other.
func (r *MCPServerReconciler) reconcileNetworkPoliciesAt(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer, beforePod bool) error {
	if !appliesPoliciesAt(mcpServer, beforePod) {
		return nil
	}
	return r.reconcileNetworkPolicies(ctx, mcpServer)
}

func appliesPoliciesAt(mcpServer *kubemootv1alpha1.MCPServer, beforePod bool) bool {
	return (mcpServer.Spec.IsolatedExecution != nil) == beforePod
}

// reconcileGuardedDeployment reconciles the Deployment after the egress rule it needs: a pod that runs
// agent-written programs is not made without one.
func (r *MCPServerReconciler) reconcileGuardedDeployment(
	ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer,
) (*appsv1.Deployment, error) {
	if err := r.reconcileNetworkPoliciesAt(ctx, mcpServer, true); err != nil {
		return nil, fmt.Errorf("network policies: %w", err)
	}
	return r.reconcileDeployment(ctx, mcpServer)
}
