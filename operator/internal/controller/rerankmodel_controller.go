/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"sort"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// rerankRecheck is the safety net for a reranker that is Available: its server's changes wake the
// reconcile, so the normal path never waits for it.
const rerankRecheck = 5 * time.Minute

// RerankModelReconciler reconciles a RerankModel: it finds the ModelServer that serves the model,
// says where and in which protocol to reach it, and records what serves it. It does not download
// models: a rerank server is started with its model (vLLM serves the models it was started with).
type RerankModelReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=rerankmodels,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=rerankmodels/status,verbs=get;update;patch

// Reconcile binds the RerankModel to its server.
func (r *RerankModelReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	rm := &kubemootv1alpha1.RerankModel{}
	if err := r.Get(ctx, req.NamespacedName, rm); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !rm.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	server, why, err := r.findServer(ctx, rm)
	if err != nil {
		return ctrl.Result{}, err
	}
	if server == nil {
		rm.Status.BoundServer, rm.Status.Endpoint, rm.Status.Protocol = "", "", ""
		return r.report(ctx, rm, statePending, false, why)
	}
	rm.Status.BoundServer = server.Name
	rm.Status.Endpoint = server.EndpointFor(rm.Spec.Model)
	rm.Status.Protocol = rerankProtocolFor(rm, server)
	rm.Status.Identity = rerankIdentity(rm)
	return r.report(ctx, rm, stateAvailable, true, fmt.Sprintf("Rerank model %s is served by ModelServer %s", rm.Spec.Model, server.Name))
}

// rerankProtocolFor is the protocol the query service speaks to the server: the declared one, else
// vllm for a vLLM server and tei for any other.
func rerankProtocolFor(rm *kubemootv1alpha1.RerankModel, server *kubemootv1alpha1.ModelServer) kubemootv1alpha1.RerankProtocol {
	if rm.Spec.Protocol != "" {
		return rm.Spec.Protocol
	}
	if server.Spec.Type == kubemootv1alpha1.ServerTypeVLLM {
		return kubemootv1alpha1.RerankProtocolVLLM
	}
	return kubemootv1alpha1.RerankProtocolTEI
}

// rerankIdentity is the declared source of the weights; nil when none is declared.
func rerankIdentity(rm *kubemootv1alpha1.RerankModel) *kubemootv1alpha1.ModelIdentity {
	return embeddingIdentity(&kubemootv1alpha1.EmbeddingModel{Spec: kubemootv1alpha1.EmbeddingModelSpec{Source: rm.Spec.Source}}, nil)
}

// findServer is the ready ModelServer that serves the model: the one spec.serverRef names, else the
// first, by name, vLLM server that lists the model. The string says why there is none.
func (r *RerankModelReconciler) findServer(ctx context.Context, rm *kubemootv1alpha1.RerankModel) (*kubemootv1alpha1.ModelServer, string, error) {
	var servers kubemootv1alpha1.ModelServerList
	if err := r.List(ctx, &servers); err != nil {
		return nil, "", err
	}
	sort.Slice(servers.Items, func(i, j int) bool { return servers.Items[i].Name < servers.Items[j].Name })
	for i := range servers.Items {
		s := &servers.Items[i]
		if rm.Spec.ServerRef != "" {
			if s.Name == rm.Spec.ServerRef {
				return usableServer(s, rm)
			}
			continue
		}
		if s.Status.Ready && s.Spec.Type == kubemootv1alpha1.ServerTypeVLLM && s.EndpointFor(rm.Spec.Model) != "" {
			return s, "", nil
		}
	}
	if rm.Spec.ServerRef != "" {
		return nil, fmt.Sprintf("ModelServer '%s' not found", rm.Spec.ServerRef), nil
	}
	return nil, fmt.Sprintf("No ready vLLM ModelServer serves %s; serve it there, or set spec.serverRef", rm.Spec.Model), nil
}

func usableServer(s *kubemootv1alpha1.ModelServer, rm *kubemootv1alpha1.RerankModel) (*kubemootv1alpha1.ModelServer, string, error) {
	switch {
	case !s.Status.Ready:
		return nil, fmt.Sprintf("Waiting for ModelServer '%s' to be ready", s.Name), nil
	case s.EndpointFor(rm.Spec.Model) == "":
		return nil, fmt.Sprintf("ModelServer '%s' does not serve %s", s.Name, rm.Spec.Model), nil
	}
	return s, "", nil
}

// report writes the status and the Ready condition.
func (r *RerankModelReconciler) report(ctx context.Context, rm *kubemootv1alpha1.RerankModel, state string, ready bool, message string) (ctrl.Result, error) {
	rm.Status.State, rm.Status.Ready, rm.Status.Message = state, ready, message
	status := metav1.ConditionFalse
	if ready {
		status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&rm.Status.Conditions, metav1.Condition{
		Type: conditionTypeReady, Status: status, Reason: state, Message: message, LastTransitionTime: metav1.Now(),
	})
	if err := r.Status().Update(ctx, rm); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to update RerankModel status")
		return ctrl.Result{}, err
	}
	if ready {
		return ctrl.Result{RequeueAfter: rerankRecheck}, nil
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

// SetupWithManager sets up the controller with the Manager. A ModelServer that becomes ready, moves
// or stops serving a model wakes the RerankModels, so the binding follows it at once.
func (r *RerankModelReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.RerankModel{}).
		Named("rerankmodel").
		Watches(&kubemootv1alpha1.ModelServer{}, handler.EnqueueRequestsFromMapFunc(r.allRerankModels),
			builder.WithPredicates(modelServerEmbeddingPredicate())).
		Complete(r)
}

func (r *RerankModelReconciler) allRerankModels(ctx context.Context, _ client.Object) []ctrl.Request {
	var list kubemootv1alpha1.RerankModelList
	if err := r.List(ctx, &list); err != nil {
		return nil
	}
	reqs := make([]ctrl.Request, 0, len(list.Items))
	for i := range list.Items {
		reqs = append(reqs, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return reqs
}
