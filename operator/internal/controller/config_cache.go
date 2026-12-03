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
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// DefaultKubemootConfigName is the expected name for the singleton KubemootConfig
const DefaultKubemootConfigName = "default"

// Fallback defaults when no KubemootConfig exists
const (
	FallbackIndexerImage           = "ghcr.io/kubemoot/indexer:latest"
	FallbackQueryServiceImage      = "ghcr.io/kubemoot/query-service:latest"
	FallbackQueryServiceGoImage    = "ghcr.io/kubemoot/query-service-go:latest"
	FallbackAgentRuntimeImage      = "ghcr.io/kubemoot/agent-runtime:latest"
	FallbackAgentSidecarImage      = "ghcr.io/kubemoot/agent-sidecar:latest"
	FallbackHarnessGooseImage      = "ghcr.io/kubemoot/harness-goose:latest"
	FallbackMcpGatewayImage        = "ghcr.io/kubemoot/mcp-gateway:latest"
	FallbackMcpBridgeImage         = "ghcr.io/kubemoot/mcp-bridge:latest"
	FallbackDiscussionGatewayImage = "ghcr.io/kubemoot/discussion-gateway:latest"
	FallbackDoclingServeImage      = "quay.io/docling-project/docling-serve-cpu:latest"
	FallbackFitnessRunnerImage     = "ghcr.io/kubemoot/fitness-runner:latest"
	FallbackVectorStoreType        = "pgvector"
	FallbackEmbeddingModel         = "nomic-embed"
	// FallbackMaxIndexBuildsPerServer is how many index builds one embedding server runs at once.
	FallbackMaxIndexBuildsPerServer int32 = 2
)

// ConfigCache provides thread-safe access to the KubemootConfig
// This cache is shared among all controllers to avoid hardcoded defaults
type ConfigCache struct {
	mu     sync.RWMutex
	config *kubemootv1alpha1.KubemootConfig
}

// NewConfigCache creates a new ConfigCache instance
func NewConfigCache() *ConfigCache {
	return &ConfigCache{}
}

// Update stores a new KubemootConfig in the cache
func (c *ConfigCache) Update(config *kubemootv1alpha1.KubemootConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.config = config.DeepCopy()
}

// Clear removes the cached configuration
func (c *ConfigCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.config = nil
}

// GetConfig returns the current KubemootConfig or nil if not set
func (c *ConfigCache) GetConfig() *kubemootv1alpha1.KubemootConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil {
		return nil
	}
	return c.config.DeepCopy()
}

// GetIndexerImage returns the indexer image from config or fallback
func (c *ConfigCache) GetIndexerImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.Indexer != "" {
		return c.config.Spec.Images.Indexer
	}
	return FallbackIndexerImage
}

// GetQueryServiceImage returns the query service image from config or fallback
func (c *ConfigCache) GetQueryServiceImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.QueryService != "" {
		return c.config.Spec.Images.QueryService
	}
	return FallbackQueryServiceImage
}

// GetQueryServiceGoImage returns the Go query service image from config or fallback
func (c *ConfigCache) GetQueryServiceGoImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.QueryServiceGo != "" {
		return c.config.Spec.Images.QueryServiceGo
	}
	return FallbackQueryServiceGoImage
}

// GetQueryServiceEngine returns the query service engine: go unless the KubemootConfig
// chooses python. A nil cache, no config and an unknown value all read as go.
func (c *ConfigCache) GetQueryServiceEngine() kubemootv1alpha1.QueryServiceEngine {
	if c == nil {
		return kubemootv1alpha1.QueryServiceEngineGo
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.QueryService != nil &&
		c.config.Spec.QueryService.Engine == kubemootv1alpha1.QueryServiceEnginePython {
		return kubemootv1alpha1.QueryServiceEnginePython
	}
	return kubemootv1alpha1.QueryServiceEngineGo
}

// GetAgentRuntimeImage returns the agent runtime image from config or fallback
func (c *ConfigCache) GetAgentRuntimeImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.AgentRuntime != "" {
		return c.config.Spec.Images.AgentRuntime
	}
	return FallbackAgentRuntimeImage
}

// GetHarnessImage returns the image Kubemoot builds for a named harness, from config or fallback.
// It is empty for a harness Kubemoot ships no image for.
func (c *ConfigCache) GetHarnessImage(name string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if name != HarnessNameGoose {
		return ""
	}
	if c.config != nil && c.config.Spec.Images.HarnessGoose != "" {
		return c.config.Spec.Images.HarnessGoose
	}
	return FallbackHarnessGooseImage
}

// GetAgentSidecarImage returns the Moot Mesh sidecar image from config or fallback
func (c *ConfigCache) GetAgentSidecarImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.AgentSidecar != "" {
		return c.config.Spec.Images.AgentSidecar
	}
	return FallbackAgentSidecarImage
}

// GetMcpGatewayImage returns the MCP gateway image from config or fallback
func (c *ConfigCache) GetMcpGatewayImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.McpGateway != "" {
		return c.config.Spec.Images.McpGateway
	}
	return FallbackMcpGatewayImage
}

// GetMcpBridgeImage returns the MCP bridge image from config or fallback
func (c *ConfigCache) GetMcpBridgeImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.McpBridge != "" {
		return c.config.Spec.Images.McpBridge
	}
	return FallbackMcpBridgeImage
}

// GetDiscussionGatewayImage returns the discussion gateway image from config or fallback
func (c *ConfigCache) GetDiscussionGatewayImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.DiscussionGateway != "" {
		return c.config.Spec.Images.DiscussionGateway
	}
	return FallbackDiscussionGatewayImage
}

// GetDoclingServeImage returns the docling-serve image from config or fallback
func (c *ConfigCache) GetDoclingServeImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.DoclingServe != "" {
		return c.config.Spec.Images.DoclingServe
	}
	return FallbackDoclingServeImage
}

// GetFitnessRunnerImage returns the fitness runner image from config or fallback
func (c *ConfigCache) GetFitnessRunnerImage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Images.FitnessRunner != "" {
		return c.config.Spec.Images.FitnessRunner
	}
	return FallbackFitnessRunnerImage
}

// Refresh loads the "default" KubemootConfig from the reader into the cache, and clears the
// cache when it does not exist. On a read error the cache is left as it was.
func (c *ConfigCache) Refresh(ctx context.Context, reader client.Reader) error {
	config := &kubemootv1alpha1.KubemootConfig{}
	err := reader.Get(ctx, client.ObjectKey{Name: DefaultKubemootConfigName}, config)
	if apierrors.IsNotFound(err) {
		c.Clear()
		return nil
	}
	if err != nil {
		return err
	}
	c.Update(config)
	return nil
}

// Prime loads the "default" KubemootConfig once, before the manager's controllers
// start, so the first reconciles of Agents, Crews, and RAGSources already see the
// configured images and pull secrets rather than the fallbacks. A missing config is
// not an error: the cache stays on fallbacks until the KubemootConfig controller
// sees one.
func (c *ConfigCache) Prime(ctx context.Context, reader client.Reader) error {
	return c.Refresh(ctx, reader)
}

// GetImagePullSecrets returns the image pull secrets from config or default
func (c *ConfigCache) GetImagePullSecrets() []corev1.LocalObjectReference {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && len(c.config.Spec.Defaults.ImagePullSecrets) > 0 {
		// Return a copy to avoid mutation
		secrets := make([]corev1.LocalObjectReference, len(c.config.Spec.Defaults.ImagePullSecrets))
		copy(secrets, c.config.Spec.Defaults.ImagePullSecrets)
		return secrets
	}
	// No fallback: the public registry needs no pull secret. A private mirror
	// declares its secret in KubemootConfig.spec.defaults.imagePullSecrets.
	return nil
}

// GetAgentResources returns a copy of the KubemootConfig default resources for agent
// containers; nil when none are configured.
func (c *ConfigCache) GetAgentResources() *corev1.ResourceRequirements {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil || c.config.Spec.Defaults.AgentResources == nil {
		return nil
	}
	return c.config.Spec.Defaults.AgentResources.DeepCopy()
}

// GetMootNamespacePattern returns the install default of a Moot's namespace pattern: * unless
// KubemootConfig moot.namespacePattern says otherwise.
func (c *ConfigCache) GetMootNamespacePattern() string {
	if c == nil {
		return kubemootv1alpha1.DefaultMootNamespacePattern
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Moot != nil && c.config.Spec.Moot.NamespacePattern != "" {
		return c.config.Spec.Moot.NamespacePattern
	}
	return kubemootv1alpha1.DefaultMootNamespacePattern
}

// GetAgentRuntimeClassName returns the KubemootConfig default RuntimeClass for agent pods;
// empty when none is configured.
func (c *ConfigCache) GetAgentRuntimeClassName() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil {
		return ""
	}
	return c.config.Spec.Defaults.AgentRuntimeClassName
}

// GetMaxIndexBuildsPerServer returns how many index builds may run at once against one
// embedding server, from config or fallback
func (c *ConfigCache) GetMaxIndexBuildsPerServer() int32 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Defaults.MaxIndexBuildsPerServer > 0 {
		return c.config.Spec.Defaults.MaxIndexBuildsPerServer
	}
	return FallbackMaxIndexBuildsPerServer
}

// GetVectorStoreType returns the default vector store type from config or fallback
func (c *ConfigCache) GetVectorStoreType() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Defaults.VectorStoreType != "" {
		return c.config.Spec.Defaults.VectorStoreType
	}
	return FallbackVectorStoreType
}

// GetEmbeddingModel returns the default embedding model from config or fallback
func (c *ConfigCache) GetEmbeddingModel() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Defaults.EmbeddingModel != "" {
		return c.config.Spec.Defaults.EmbeddingModel
	}
	return FallbackEmbeddingModel
}

// GetVectorStoreEndpoint returns the default vector store endpoint from config
// Returns empty string when not configured (disables automatic tool indexing)
func (c *ConfigCache) GetVectorStoreEndpoint() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil {
		return c.config.Spec.Defaults.VectorStoreEndpoint
	}
	return ""
}

// GetOTelCollectorEndpoint returns the default OTel collector endpoint from config
func (c *ConfigCache) GetOTelCollectorEndpoint() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil {
		return c.config.Spec.Defaults.OTelCollectorEndpoint
	}
	return ""
}

// GetWorkspaceDefaultAccess returns the cluster-wide default workspace access, or empty when
// KubemootConfig declares none.
func (c *ConfigCache) GetWorkspaceDefaultAccess() kubemootv1alpha1.WorkspaceAccess {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Workspace != nil {
		return c.config.Spec.Workspace.DefaultAccess
	}
	return ""
}

// GetWorkspaceQueryEngine returns the engine behind workspace_query; an unset engine is sqlite.
func (c *ConfigCache) GetWorkspaceQueryEngine() kubemootv1alpha1.WorkspaceQueryEngine {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil {
		return configuredQueryEngine(c.config)
	}
	return kubemootv1alpha1.WorkspaceQueryEngineSQLite
}

// IsConfigured returns true if a KubemootConfig has been loaded
func (c *ConfigCache) IsConfigured() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.config != nil
}

// GetSchedulerConfig returns the scheduler configuration or nil if not set
func (c *ConfigCache) GetSchedulerConfig() *kubemootv1alpha1.SchedulerConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Defaults.Scheduler != nil {
		return c.config.Spec.Defaults.Scheduler.DeepCopy()
	}
	return nil
}

// GetPlacementServiceURL returns the placement service URL when the realm has
// the service enabled, or "" when it is off or has no URL.
func (c *ConfigCache) GetPlacementServiceURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil || c.config.Spec.Defaults.Scheduler == nil {
		return ""
	}
	ps := c.config.Spec.Defaults.Scheduler.PlacementService
	if ps == nil || !ps.Enabled {
		return ""
	}
	return ps.URL
}

// GetCoordinatorEventLog reports whether the realm turns the coordinators' decision log on.
// Unset is on, also when the realm has no KubemootConfig or no coordinator block.
func (c *ConfigCache) GetCoordinatorEventLog() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return coordinatorEventLogOn(c.coordinatorConfig())
}

// GetCoordinatorResumeMaxAge is the realm's limit on how old a thread may be to be resumed
// (a Go duration; "0" or empty: no limit). Empty when the realm sets none.
func (c *ConfigCache) GetCoordinatorResumeMaxAge() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	co := c.coordinatorConfig()
	if co == nil {
		return ""
	}
	return co.ResumeMaxAge
}

// GetCoordinatorResume reports whether the realm lets a restarted coordinator resume its threads.
// Unset is on, also when the realm has no KubemootConfig or no coordinator block. Resume rebuilds
// a thread from the log, so it counts only with the log on.
func (c *ConfigCache) GetCoordinatorResume() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	co := c.coordinatorConfig()
	return coordinatorEventLogOn(co) && coordinatorResumeOn(co)
}

// GetCoordinatorLease reports whether the realm lets more than one coordinator replica run, each
// owning the threads it holds a lease for. Unset is off. Leases take threads over through resume,
// which needs the log, so the setting counts only with both on.
func (c *ConfigCache) GetCoordinatorLease() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	co := c.coordinatorConfig()
	return co != nil && co.Lease && coordinatorEventLogOn(co) && coordinatorResumeOn(co)
}

// coordinatorEventLogOn reads the log setting of a coordinator block: unset (nil block or nil
// field) is on.
func coordinatorEventLogOn(co *kubemootv1alpha1.CoordinatorConfig) bool {
	return co == nil || co.EventLog == nil || *co.EventLog
}

// coordinatorResumeOn reads the resume setting of a coordinator block: unset is on.
func coordinatorResumeOn(co *kubemootv1alpha1.CoordinatorConfig) bool {
	return co == nil || co.Resume == nil || *co.Resume
}

// coordinatorConfig is the realm's coordinator block, or nil. The caller holds the lock.
func (c *ConfigCache) coordinatorConfig() *kubemootv1alpha1.CoordinatorConfig {
	if c.config == nil {
		return nil
	}
	return c.config.Spec.Coordinator
}

// GetPlacementPolicy returns the realm's default placement policy, or "" when unset.
func (c *ConfigCache) GetPlacementPolicy() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config != nil && c.config.Spec.Defaults.Scheduler != nil {
		return c.config.Spec.Defaults.Scheduler.PlacementPolicy
	}
	return ""
}

// IsSchedulerEnabled returns true if the scheduler is configured and enabled
func (c *ConfigCache) IsSchedulerEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.config != nil &&
		c.config.Spec.Defaults.Scheduler != nil &&
		c.config.Spec.Defaults.Scheduler.Enabled
}
