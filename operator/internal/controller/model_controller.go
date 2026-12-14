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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
)

const modelFinalizer = "kubemoot.ai/model-finalizer"

// ModelReconciler reconciles a Model object
type ModelReconciler struct {
	client.Client
	Scheme     *runtime.Scheme
	HTTPClient *http.Client

	// APIReader reads straight from the API server, bypassing the informer cache.
	// A deletion that follows a cached "server not found" is confirmed through it.
	// Nil falls back to Client.
	APIReader client.Reader

	// Recorder emits events on a Model the operator removes. Nil emits none.
	Recorder events.EventRecorder

	// Pulls tracks the downloads this process has started. The operator shares one
	// tracker between the controllers that download models; a reconciler without
	// one uses a private tracker.
	Pulls *PullTracker
}

// pullTracker returns the shared tracker, or a private one created on first use.
func (r *ModelReconciler) tracker() *PullTracker {
	return trackerOrNew(&r.Pulls)
}

// The Ollama /api/tags and /api/ps answers are read by the Ollama engine adapter;
// these names keep the model controllers on the same types.
type (
	// OllamaTagsResponse is the /api/tags answer.
	OllamaTagsResponse = ollama.TagsResponse
	// OllamaModelInfo is one downloaded model in /api/tags.
	OllamaModelInfo = ollama.ModelInfo
	// OllamaModelDetails is the format and size detail of a downloaded model.
	OllamaModelDetails = ollama.ModelDetails
	// OllamaRunningModelsResponse is the /api/ps answer.
	OllamaRunningModelsResponse = ollama.RunningModelsResponse
	// OllamaRunningModel is one loaded model in /api/ps.
	OllamaRunningModel = ollama.RunningModel
)

// OllamaPullRequest represents a pull request to Ollama
type OllamaPullRequest struct {
	Name   string `json:"name"`
	Stream bool   `json:"stream"`
}

// OllamaPullResponse represents the response from Ollama /api/pull
type OllamaPullResponse struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
}

// OllamaDeleteRequest represents a delete request to Ollama
type OllamaDeleteRequest struct {
	Name string `json:"name"`
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=models,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=models/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=models/finalizers,verbs=update

// Reconcile is part of the main kubernetes reconciliation loop
func (r *ModelReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the Model instance
	model := &aiv1alpha1.Model{}
	if err := r.Get(ctx, req.NamespacedName, model); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	log.Info("Reconciling Model", "name", model.Name, "model", model.Spec.Model, "serverRef", model.Spec.ServerRef)

	if res, done, err := r.reconcileOutOfService(ctx, model); done {
		return res, err
	}

	// Get the referenced ModelServer (search cluster-wide — servers are
	// infrastructure and may be in a different namespace than the Model)
	server, err := r.findModelServer(ctx, model.Spec.ServerRef)
	if err != nil {
		return r.reconcileMissingServer(ctx, model, err)
	}

	// A source that does not fit the server's engine is reported, never guessed at.
	if msg := sourceMismatch(model, server.Spec.Type); msg != "" {
		setSourceCondition(model, metav1.ConditionFalse, reasonSourceEngineMismatch, msg)
		return r.updateModelStatus(ctx, model, stateError, false, msg, nil)
	}
	setSourceCondition(model, metav1.ConditionTrue, reasonSourceFitsEngine, "The source fits the server's engine")

	// Check if server is ready
	if !server.Status.Ready {
		return r.updateModelStatus(ctx, model, "Pending", false, fmt.Sprintf("Waiting for ModelServer %s to be ready", model.Spec.ServerRef), nil)
	}

	// Add finalizer if not present
	if !controllerutil.ContainsFinalizer(model, modelFinalizer) {
		if err := addFinalizer(ctx, r.Client, model, modelFinalizer); err != nil {
			return ctrl.Result{}, err
		}
		return requeueNow(), nil
	}

	switch server.Spec.Type {
	case aiv1alpha1.ServerTypeOllama:
		return r.reconcileOllamaModel(ctx, model, server)
	case aiv1alpha1.ServerTypeVLLM:
		return r.reconcileVLLMModel(ctx, model, server)
	default:
		return r.updateModelStatus(ctx, model, phaseError, false, aiv1alpha1.UnsupportedServerTypeMessage, nil)
	}
}

// reconcileMissingServer handles a Model whose server is unnamed or does not
// exist. An auto-provisioned Model is removed, since nothing it could run on is
// left and the operator provisions again against an existing server when a crew
// needs the model. A Model a person wrote is only reported in its status. A
// failure to list the servers is returned for a retry, never read as a missing
// server.
func (r *ModelReconciler) reconcileMissingServer(ctx context.Context, model *aiv1alpha1.Model, err error) (ctrl.Result, error) {
	if !errors.Is(err, errModelServerNotFound) {
		return ctrl.Result{}, err
	}
	if model.Labels[annoAutoProvisioned] == "true" {
		return r.removeOrphan(ctx, model)
	}
	msg := fmt.Sprintf("ModelServer %s not found", model.Spec.ServerRef)
	if model.Spec.ServerRef == "" {
		msg = "Model names no ModelServer (spec.serverRef is empty)"
	}
	return r.updateModelStatus(ctx, model, phaseError, false, msg, nil)
}

// removeOrphan deletes an auto-provisioned Model after an uncached read confirms
// its server is absent. A server the cache missed keeps the Model; a failed read
// is returned for a retry. An empty serverRef names no server, so it needs no read.
func (r *ModelReconciler) removeOrphan(ctx context.Context, model *aiv1alpha1.Model) (ctrl.Result, error) {
	if ref := model.Spec.ServerRef; ref != "" {
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		servers := &aiv1alpha1.ModelServerList{}
		if err := reader.List(ctx, servers); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to confirm ModelServer %q is absent: %w", ref, err)
		}
		for i := range servers.Items {
			if servers.Items[i].Name == ref {
				return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
			}
		}
	}
	reason := fmt.Sprintf("ModelServer %q does not exist", model.Spec.ServerRef)
	if model.Spec.ServerRef == "" {
		reason = "Model names no ModelServer (spec.serverRef is empty)"
	}
	if r.Recorder != nil {
		r.Recorder.Eventf(model, nil, corev1.EventTypeNormal, "RemovingOrphan", "Delete", "Removing auto-provisioned Model: %s", reason)
	}
	logf.FromContext(ctx).Info("Removing auto-provisioned Model whose ModelServer is gone", "model", model.Name, "serverRef", model.Spec.ServerRef)
	return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, model))
}

// reconcileOutOfService handles a Model that needs no server work. A deleting Model
// is released before its server is looked up, so a server that is gone or not
// ready never leaves the finalizer stuck. A disabled Model is out of the catalog:
// nothing is pulled and no agent binds to it; it takes no finalizer, so deleting one
// that never had it removes no file from the server. done reports that the Model
// was handled.
func (r *ModelReconciler) reconcileOutOfService(ctx context.Context, model *aiv1alpha1.Model) (res ctrl.Result, done bool, err error) {
	if !model.DeletionTimestamp.IsZero() {
		res, err = r.reconcileDeletion(ctx, model)
		return res, true, err
	}
	if model.Spec.Disabled {
		res, err = r.updateModelStatus(ctx, model, stateDisabled, false, "Disabled: kept out of the model catalog", nil)
		return res, true, err
	}
	return ctrl.Result{}, false, nil
}

// reconcileOllamaModel handles Ollama model reconciliation
func (r *ModelReconciler) reconcileOllamaModel(ctx context.Context, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	httpClient := r.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	// Check if model exists locally in Ollama
	modelInfo, err := r.getOllamaModelInfo(ctx, httpClient, server.Spec.Endpoint, model.OllamaTag())
	if err != nil {
		// The probe failed (server busy or momentarily unreachable). That is not
		// proof the model is absent, so do not start a pull. Keep the current state
		// and retry shortly: a model that was already Available stays Available
		// across a transient blip.
		log.Error(err, "Failed to probe model in Ollama; retrying without changing state", "model", model.OllamaTag())
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	if modelInfo == nil {
		// Model genuinely absent from the server — pull it.
		log.Info("Model not found in Ollama, initiating pull", "model", model.OllamaTag())
		return r.reconcilePull(ctx, httpClient, model, server)
	}

	// The model is listed, so any finished pull record is stale.
	r.tracker().forget(pullKey(model.Spec.ServerRef, model.OllamaTag()))
	return r.reportOllamaModel(ctx, httpClient, model, server, modelInfo)
}

// reportOllamaModel records a model the server lists as present.
func (r *ModelReconciler) reportOllamaModel(ctx context.Context, httpClient *http.Client, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer, modelInfo *OllamaModelInfo) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// The /api/tags probe already confirmed the model is present, so it is
	// Available and Ready for scheduling regardless of VRAM residency. isModelLoaded
	// only refines Available -> Loaded. A transient /api/ps error therefore must NOT
	// requeue-without-status the way the /api/tags error does: that would leave a
	// confirmed-present model stuck un-Ready and its agents Unschedulable — the very
	// bug this change fixes. We report Available and let the periodic requeue upgrade
	// the label later.
	loaded, err := r.isModelLoaded(ctx, httpClient, server.Spec.Endpoint, model.OllamaTag())
	if err != nil {
		log.Error(err, "Failed to check if model is loaded; reporting Available pending re-check", "model", model.OllamaTag())
	}

	// Update status with model info
	info := &aiv1alpha1.ModelInfo{
		Size:         formatBytes(modelInfo.Size),
		Parameters:   modelInfo.Details.ParameterSize,
		Family:       modelInfo.Details.Family,
		Quantization: modelInfo.Details.QuantizationLevel,
		Format:       modelInfo.Details.Format,
		Digest:       modelInfo.Digest,
		ModifiedAt:   modelInfo.ModifiedAt,
	}

	state := stateAvailable
	if loaded {
		state = stateLoaded
	}

	return r.updateModelStatus(ctx, model, state, true, "Model available", info)
}

// listOllamaTags lists the models downloaded on an Ollama server.
func listOllamaTags(ctx context.Context, httpClient *http.Client, endpoint string) ([]OllamaModelInfo, error) {
	return ollama.ListTags(ctx, httpClient, endpoint)
}

// getOllamaModelInfo retrieves model info from Ollama; nil means the model is absent. An untagged
// name is name:latest, which is how Ollama lists it, so a Model written without a tag finds its
// download instead of pulling and waiting for a name that never appears.
func (r *ModelReconciler) getOllamaModelInfo(ctx context.Context, httpClient *http.Client, endpoint, modelName string) (*OllamaModelInfo, error) {
	models, err := listOllamaTags(ctx, httpClient, endpoint)
	if err != nil {
		return nil, err
	}
	for _, m := range models {
		if aiv1alpha1.SameModel(m.Name, modelName) {
			return &m, nil
		}
	}
	return nil, nil
}

// isModelLoaded checks if a model is currently loaded in Ollama. An answer Ollama
// gave but that cannot be read (an older version without /api/ps) counts as not
// loaded; only a failure to reach it is an error.
func (r *ModelReconciler) isModelLoaded(ctx context.Context, httpClient *http.Client, endpoint, modelName string) (bool, error) {
	running, err := ollama.ListRunning(ctx, httpClient, endpoint)
	if err != nil {
		var status *ollama.StatusError
		var decode *ollama.DecodeError
		if errors.As(err, &status) || errors.As(err, &decode) {
			return false, nil
		}
		return false, err
	}
	for _, m := range running {
		if aiv1alpha1.SameModel(m.Name, modelName) {
			return true, nil
		}
	}
	return false, nil
}

// reconcilePull drives the download of a model the server does not list. The pull
// runs in a goroutine that outlives the reconcile, so this returns at once: it starts
// the pull, reports the progress of a running one, or reports how a finished one
// ended. A pull is tracked per server and tag, so a second reconcile (or a second
// Model with the same tag) never starts a duplicate. After an operator restart the
// tracker is empty, so a Model still Pulling starts its pull again and Ollama
// resumes the partial download.
func (r *ModelReconciler) reconcilePull(ctx context.Context, httpClient *http.Client, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer) (ctrl.Result, error) {
	key := pullKey(model.Spec.ServerRef, model.OllamaTag())
	if err := releaseStalePulls(ctx, r.Client, r.tracker(), model, key); err != nil {
		return ctrl.Result{}, err
	}
	step := r.tracker().advance(key, model.UID, newPullStream(server, model.OllamaTag(), httpClient))
	switch step.phase {
	case pullSucceeded:
		return r.reconcileAfterPull(ctx, httpClient, model, server, "success")
	case pullFailed:
		return r.updateModelStatus(ctx, model, stateError, false, step.err.Error(), nil)
	}
	model.Status.Pull = step.progress
	return r.updateModelStatus(ctx, model, statePulling, false, pullMessage(step.progress), nil)
}

// serverFreeBytes is the server's estimated free disk, or 0 when unknown.
func serverFreeBytes(server *aiv1alpha1.ModelServer) int64 {
	if server.Status.Storage == nil {
		return 0
	}
	return server.Status.Storage.FreeBytes
}

// reconcileAfterPull acts on what the server lists once a pull has returned 200.
// A model that is now listed is reported at once. One that is not listed yet stays
// Pulling, and updateModelStatus polls a Pulling model every 10s, so a pull that
// reports success without the model ever appearing cannot loop tightly.
func (r *ModelReconciler) reconcileAfterPull(ctx context.Context, httpClient *http.Client, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer, pullStatus string) (ctrl.Result, error) {
	modelInfo, err := r.getOllamaModelInfo(ctx, httpClient, server.Spec.Endpoint, model.OllamaTag())
	if err == nil && modelInfo != nil {
		return r.reportOllamaModel(ctx, httpClient, model, server, modelInfo)
	}
	reason := "the model is not listed yet"
	if err != nil {
		reason = fmt.Sprintf("listing the model failed: %v", err)
	}
	if pullStatus == "" {
		pullStatus = "no status"
	}
	return r.updateModelStatus(ctx, model, statePulling, false, fmt.Sprintf("Pull reported %q; %s", pullStatus, reason), nil)
}

// reconcileDeletion looks up the Model's server and hands the deletion on.
// A server that no longer exists has nothing left to clean up.
func (r *ModelReconciler) reconcileDeletion(ctx context.Context, model *aiv1alpha1.Model) (ctrl.Result, error) {
	server, err := r.findModelServer(ctx, model.Spec.ServerRef)
	if err != nil {
		logf.FromContext(ctx).Info("ModelServer is gone, releasing Model without a model-server delete", "serverRef", model.Spec.ServerRef)
		server = nil
	}
	return r.handleDeletion(ctx, model, server)
}

// handleDeletion removes the model file from the server unless another Model on
// the same server still uses the tag, then releases the finalizer. A failed
// delete on a Ready server is returned so the finalizer stays and the deletion
// retries. A nil server means it is gone, and a server that is not Ready cannot
// be asked (see cleanUpOnServer); either way only the finalizer is released.
func (r *ModelReconciler) handleDeletion(ctx context.Context, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if !controllerutil.ContainsFinalizer(model, modelFinalizer) {
		return ctrl.Result{}, nil
	}

	log.Info("Handling model deletion", "model", model.OllamaTag())

	// A source that is not an Ollama one never pulled anything, so there is no
	// file to remove and no pull to stop.
	if model.OllamaTag() == "" {
		return ctrl.Result{}, removeFinalizer(ctx, r.Client, model, modelFinalizer)
	}

	key := pullKey(model.Spec.ServerRef, model.OllamaTag())
	inUse, err := tagWantedElsewhere(ctx, r.Client, model, key)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("checking other Models for tag %s: %w", model.OllamaTag(), err)
	}
	if !inUse {
		// Stop a download of the tag that is still running before the file is removed.
		r.tracker().abandon(key)
	}

	if err := r.cleanUpOnServer(ctx, model, server, inUse); err != nil {
		return ctrl.Result{}, err
	}

	if err := removeFinalizer(ctx, r.Client, model, modelFinalizer); err != nil {
		return ctrl.Result{}, err
	}

	log.Info("Model deleted successfully", "model", model.OllamaTag())
	return ctrl.Result{}, nil
}

// cleanUpOnServer removes the Model's file from its server when the server can
// be asked: an Ollama server that is Ready. A server that is gone, of another
// engine, or not Ready (its server scaled to zero, say) cannot be asked, and a
// finalizer must not wait for it: the Model is released and the file stays on the
// server's disk for its owner to remove. A Ready server whose
// delete fails is returned, so the deletion retries until the server answers or
// stops being Ready.
func (r *ModelReconciler) cleanUpOnServer(ctx context.Context, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer, inUse bool) error {
	if server == nil || server.Spec.Type != aiv1alpha1.ServerTypeOllama {
		return nil
	}
	if !server.Status.Ready {
		logf.FromContext(ctx).Info("ModelServer is not Ready; releasing the Model without removing its file from the server",
			"model", model.OllamaTag(), "server", server.Name, "phase", server.Status.Phase)
		return nil
	}
	return r.releaseOllamaModel(ctx, model, server, inUse)
}

// releaseOllamaModel deletes the model file from Ollama unless inUse reports that
// another Model on the server uses the same tag.
func (r *ModelReconciler) releaseOllamaModel(ctx context.Context, model *aiv1alpha1.Model, server *aiv1alpha1.ModelServer, inUse bool) error {
	if inUse {
		logf.FromContext(ctx).Info("Another Model on the server uses this tag, keeping it", "model", model.OllamaTag(), "server", server.Name)
		return nil
	}
	if err := r.deleteOllamaModel(ctx, server.Spec.Endpoint, model.OllamaTag()); err != nil {
		return fmt.Errorf("deleting model %s from server %s: %w", model.OllamaTag(), server.Name, err)
	}
	return nil
}

// deleteOllamaModel deletes a model from Ollama
func (r *ModelReconciler) deleteOllamaModel(ctx context.Context, endpoint, modelName string) error {
	log := logf.FromContext(ctx)

	httpClient := r.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	deleteReq := OllamaDeleteRequest{Name: modelName}
	reqBody, err := json.Marshal(deleteReq)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, "DELETE", fmt.Sprintf("%s/api/delete", endpoint), bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		log.Info("Model not found in Ollama, already deleted", "model", modelName)
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("delete failed with status %d", resp.StatusCode)
	}

	log.Info("Model deleted from Ollama", "model", modelName)
	return nil
}

// errModelServerNotFound reports that no ModelServer has the requested name.
var errModelServerNotFound = errors.New("not found in any namespace")

// findModelServer looks up a ModelServer by name across all namespaces.
func (r *ModelReconciler) findModelServer(ctx context.Context, name string) (*aiv1alpha1.ModelServer, error) {
	serverList := &aiv1alpha1.ModelServerList{}
	if err := r.List(ctx, serverList); err != nil {
		return nil, fmt.Errorf("failed to list ModelServers: %w", err)
	}
	for i := range serverList.Items {
		if serverList.Items[i].Name == name {
			return &serverList.Items[i], nil
		}
	}
	return nil, fmt.Errorf("ModelServer %q: %w", name, errModelServerNotFound)
}

// updateModelStatus updates the Model status
func (r *ModelReconciler) updateModelStatus(ctx context.Context, model *aiv1alpha1.Model, state string, ready bool, message string, info *aiv1alpha1.ModelInfo) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	model.Status.State = state
	model.Status.Ready = ready
	model.Status.Message = message
	if state != statePulling {
		model.Status.Pull = nil
	}
	if info != nil {
		model.Status.ModelInfo = info
	}

	// Set condition
	condition := metav1.Condition{
		Type:               conditionTypeReady,
		Status:             metav1.ConditionFalse,
		Reason:             state,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	}
	if ready {
		condition.Status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&model.Status.Conditions, condition)

	if err := r.Status().Update(ctx, model); err != nil {
		log.Error(err, "Failed to update Model status")
		return ctrl.Result{}, err
	}

	// Requeue periodically to check model state
	requeueAfter := 5 * time.Minute
	if state == statePulling {
		requeueAfter = 10 * time.Second // Check pulling progress more frequently
	} else if !ready {
		requeueAfter = 30 * time.Second
	}

	return ctrl.Result{RequeueAfter: requeueAfter}, nil
}

// formatBytes converts bytes to human-readable format
func formatBytes(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}

// SetupWithManager sets up the controller with the Manager.
func (r *ModelReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&aiv1alpha1.Model{}).
		Named("model").
		// Reconcile Models concurrently; pulls run outside the reconcile, and the
		// pull tracker is safe for concurrent workers.
		WithOptions(controller.Options{MaxConcurrentReconciles: 4}).
		Complete(r)
}
