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

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MCPTransport defines the transport protocol for the MCP server
type MCPTransport string

const (
	// TransportHTTP uses HTTP for MCP communication
	TransportHTTP MCPTransport = "http"
	// TransportSSE uses Server-Sent Events for MCP communication
	TransportSSE MCPTransport = "sse"
	// TransportStdio uses stdio for MCP communication (sidecar pattern)
	TransportStdio MCPTransport = "stdio"
)

// MCPSecurityMode defines the pod security posture for the MCP server
type MCPSecurityMode string

const (
	// SecurityModeRelaxed runs the container without forcing runAsUser/runAsGroup.
	// Required for images built with uv (Python under /root/ mode 700).
	// Still enforces: no privilege escalation, drop ALL capabilities, seccomp.
	SecurityModeRelaxed MCPSecurityMode = "relaxed"
	// SecurityModeStrict enforces restricted PSS: runAsNonRoot, runAsUser:1000.
	// Use for images that don't require root filesystem access (e.g., Node.js).
	SecurityModeStrict MCPSecurityMode = "strict"
)

// SecretVolume defines a secret to mount as a volume
type SecretVolume struct {
	// Name is the name of the Kubernetes secret to mount
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// MountPath is the path where the secret will be mounted in the container
	// +kubebuilder:validation:Required
	MountPath string `json:"mountPath"`

	// SubPath optionally specifies a single key from the secret to mount as a file
	// If not specified, all keys in the secret are mounted as files
	// +optional
	SubPath string `json:"subPath,omitempty"`

	// ReadOnly specifies whether the volume should be mounted read-only
	// +kubebuilder:default=true
	// +optional
	ReadOnly *bool `json:"readOnly,omitempty"`
}

// EmptyDirVolume defines an emptyDir volume to mount (used to override baked-in configs)
type EmptyDirVolume struct {
	// MountPath is the path where the empty directory will be mounted
	// Use this to override/clear baked-in config files in MCP server images
	// +kubebuilder:validation:Required
	MountPath string `json:"mountPath"`

	// SizeLimit is the maximum size of the emptyDir volume
	// +optional
	SizeLimit string `json:"sizeLimit,omitempty"`
}

// ImageVolume mounts the files of a container image into the MCP server container, through the
// Kubernetes image volume. It needs Kubernetes 1.35 or later with containerd 2.1 or CRI-O 1.31.
// The mount is always read-only, and the image is mounted as files: it is not run, so a program in it
// that needs shared libraries of its own image does not find them.
type ImageVolume struct {
	// Image is the image to mount, pinned by digest: it ends in "@sha256:" and 64 lowercase
	// hexadecimal digits. A tag alone is refused; a tag written before the digest is accepted and the
	// digest decides. The node pulls it with the pod's image pull secrets and keeps it by digest.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:Pattern=`^[^@[:space:]]+@sha256:[a-f0-9]{64}$`
	Image string `json:"image"`

	// MountPath is the directory the image's root appears at: an absolute path other than "/", with no
	// ".." component. Each entry of the list has its own.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:XValidation:rule="self.startsWith('/') && self.split('/').exists(p, p != '' && p != '.') && !self.split('/').exists(p, p == '..')",message="mountPath must be an absolute path other than / with no .. component"
	MountPath string `json:"mountPath"`
}

// ProxyInjectionConfig defines mcp-bridge injection settings for stdio transport
// When enabled, an init container copies the mcp-bridge binary to a shared volume,
// and the main container runs mcp-bridge which spawns the original command as a child process,
// bridging its stdio to HTTP/SSE endpoints
type ProxyInjectionConfig struct {
	// Enabled controls whether proxy injection is active
	// Defaults to true for stdio transport, false for http/sse
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Image specifies the mcp-bridge image containing the bridge binary
	// The image's entrypoint must start the bridge, which copies its own binary
	// into the shared pipe directory for the MCP server container
	// Defaults to the value from KubemootConfig if not set
	// +optional
	Image string `json:"image,omitempty"`

	// Port specifies the HTTP port for the bridge to listen on
	// +kubebuilder:default=8080
	// +optional
	Port int32 `json:"port,omitempty"`
}

// ProjectedTokenSource makes a call to this server carry a short-lived ServiceAccount token that is
// projected for the calling crew's agents, bound to one audience. There is no Secret: the token is minted
// by the API server and expires on its own. A server that verifies it (a Moot's door does, for calls between
// crews) learns which crew calls without a shared credential.
type ProjectedTokenSource struct {
	// Audience is the one audience the token is bound to, so it is accepted by this server and by no other.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Audience string `json:"audience"`

	// ExpirationSeconds is how long a token lives before the kubelet projects a new one.
	// +kubebuilder:validation:Minimum=600
	// +kubebuilder:validation:Maximum=86400
	// +kubebuilder:default=3600
	// +optional
	ExpirationSeconds *int64 `json:"expirationSeconds,omitempty"`
}

// RegistryConfig configures how this MCPServer is registered with MCPGateways
// +kubebuilder:validation:XValidation:rule="!has(self.projectedToken) || !has(self.authSecretRef) || size(self.authSecretRef) == 0",message="projectedToken and authSecretRef are mutually exclusive: a projected token has no Secret"
type RegistryConfig struct {
	// Enabled controls whether this MCPServer registers with matching MCPGateways
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Categories are searchable tags for tool discovery (e.g., kubernetes, database)
	// +optional
	Categories []string `json:"categories,omitempty"`

	// AuthSecretRef references a secret containing auth credentials for this MCP server
	// The secret should have a key "bearer-token" or "api-key"
	// Used when the MCP server requires authentication from the gateway.
	// A "bearer-token" is sent as "Authorization: Bearer <token>"; an "api-key" is sent
	// in the header named by authHeader. When both keys are present, "bearer-token" wins.
	// +optional
	AuthSecretRef string `json:"authSecretRef,omitempty"`

	// AuthHeader names the HTTP header that carries the Secret's "api-key" value.
	// Defaults to X-API-Key. It has no effect on a "bearer-token", which always goes
	// in the Authorization header.
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9!#$%&'*+.^_|~-]+$`
	// +optional
	AuthHeader string `json:"authHeader,omitempty"`

	// ProjectedToken makes a call to this server carry a projected ServiceAccount token of the calling
	// crew's agents, bound to one audience, in place of a Secret. Mutually exclusive with authSecretRef.
	// +optional
	ProjectedToken *ProjectedTokenSource `json:"projectedToken,omitempty"`

	// CallerCredential makes a call to this server carry the token of the person who asked,
	// instead of the server's own credential. Unset, or mode Off, the server's own credential
	// is used as before.
	// +optional
	CallerCredential *CallerCredential `json:"callerCredential,omitempty"`
}

// CallerCredentialMode says whose credential a tool call to a server carries.
// +kubebuilder:validation:Enum=Off;Required
type CallerCredentialMode string

const (
	// CallerCredentialOff sends the server's own registered credential, as always.
	CallerCredentialOff CallerCredentialMode = "Off"
	// CallerCredentialRequired sends the asking person's token and nothing else: with no
	// token for the turn the call fails, and the server's own credential is used only to
	// list tools.
	CallerCredentialRequired CallerCredentialMode = "Required"
)

// CallerCredential configures a server's per-person credential. A crew whose discussion
// gateway has a serviceTokens verifier with passToTools holds the token; the MCP gateway
// leases it for each call.
// +kubebuilder:validation:XValidation:rule="self.mode != 'Required' || (has(self.verifier) && size(self.verifier) > 0) || (has(self.account) && size(self.account) > 0)",message="verifier or account is required when mode is Required"
// +kubebuilder:validation:XValidation:rule="!(has(self.verifier) && size(self.verifier) > 0 && has(self.account) && size(self.account) > 0)",message="verifier and account are mutually exclusive"
// +kubebuilder:validation:XValidation:rule="!has(self.account) || size(self.account) == 0 || self.mode == 'Required'",message="account needs mode Required"
// +kubebuilder:validation:XValidation:rule="!has(self.toolRequirements) || size(self.toolRequirements) == 0 || (has(self.account) && size(self.account) > 0)",message="toolRequirements needs account"
type CallerCredential struct {
	// Mode is Off (the default) or Required.
	// +kubebuilder:default=Off
	// +optional
	Mode CallerCredentialMode `json:"mode,omitempty"`

	// Verifier is the name of the crew's serviceTokens entry whose people's tokens this
	// server takes. Required with mode Required unless account is set.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`
	// +optional
	Verifier string `json:"verifier,omitempty"`

	// Account is the name of a connectedAccounts entry of a Crew in this namespace: the
	// person's token comes from the account they connected, not from a service token. Use it
	// instead of verifier; the two are mutually exclusive, and account needs mode Required.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`
	// +optional
	Account string `json:"account,omitempty"`

	// LeaseURL is the credential broker's lease endpoint for this server. Empty uses the
	// address the operator sets on the MCP gateway, which is the crew's discussion gateway.
	// +kubebuilder:validation:Pattern=`^https?://[^\s/]+(/\S*)?$`
	// +optional
	LeaseURL string `json:"leaseUrl,omitempty"`

	// OnForbidden are endpoints tried in order, with the same token, when the server's own
	// endpoint answers 403 to the person (for example a plan without the entitlement). Each
	// receives the person's token, so each must be https; plain http is allowed only for
	// localhost, 127.0.0.0/8 and ::1.
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:MaxLength=512
	// +kubebuilder:validation:items:XValidation:rule="self.startsWith('https://') || self.matches('^http://(localhost|127([.][0-9]{1,3}){3}|[[]::1[]])([:/]|$)')",message="onForbidden endpoints must be https (http only for loopback)"
	// +optional
	OnForbidden []string `json:"onForbidden,omitempty"`

	// RelayContext keeps conversationId and principalId in the call's _meta when the gateway
	// forwards it, for a tool server that calls back through the gateway. Default false: the
	// gateway removes them.
	// +kubebuilder:default=false
	// +optional
	RelayContext bool `json:"relayContext,omitempty"`

	// AccountName is how a refusal names the account to connect, for example "O'Reilly".
	// Empty uses the verifier name.
	// +kubebuilder:validation:MaxLength=64
	// +optional
	AccountName string `json:"accountName,omitempty"`

	// ToolRequirements declare, for a server that lists every tool to everyone, which tools
	// need what. The gateway lists tools per person by asking the server with the person's
	// own token; a server that answers the same to everyone cannot say who may use what, so
	// each entry here hides one tool from a person whose connected account was not granted
	// every listed scope. A tool with no entry is offered whenever the server lists it. Needs
	// account: the scopes are the ones the person granted when they connected it.
	// +listType=map
	// +listMapKey=tool
	// +kubebuilder:validation:MaxItems=64
	// +optional
	ToolRequirements []ToolRequirement `json:"toolRequirements,omitempty"`
}

// ToolRequirement says what a person's connected account needs for one tool to be offered.
type ToolRequirement struct {
	// Tool is the tool's name as the server reports it.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:Pattern=`^\S+$`
	Tool string `json:"tool"`

	// Scopes are the OAuth scopes the person's connected account must have been granted,
	// all of them, for the tool to be offered to that person.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	// +kubebuilder:validation:items:Pattern=`^\S+$`
	Scopes []string `json:"scopes"`
}

// ToolParameterOverride changes what agents see and send for one tool parameter: its
// description, and optional rules that reject a call before it reaches the server.
type ToolParameterOverride struct {
	// Description is the text agents see for this parameter
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2000
	Description string `json:"description"`

	// Rules reject a call whose value for this parameter the tool server would
	// refuse, before the call: the gateway returns the rule's message as the tool
	// error and does not call the server. Rules are checked in order and the first
	// match answers. A top-level string, number or boolean argument is checked, a number
	// or boolean by its text; strings inside an object or array are not scanned.
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Rules []ToolArgumentRule `json:"rules,omitempty"`
}

// ToolArgumentRule rejects a tool call when a parameter's text matches a pattern.
// A string, number or boolean value is checked; an absent or empty argument, an object
// or an array never matches, so the tool server's own validation still applies to it.
type ToolArgumentRule struct {
	// Reject is an RE2 regular expression searched anywhere in the argument text
	// (anchor with ^ and $ to match all of it). A pattern that does not compile is
	// rejected when the MCPServer is created or updated. Use the syntax RE2 and
	// Java share: named groups written (?P<name>...) are not portable.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=200
	// +kubebuilder:validation:XValidation:rule="''.matches(self) in [true, false]",message="reject must be a valid RE2 regular expression"
	Reject string `json:"reject"`

	// Message is what the model gets back as the tool error. Write it in ADL and name
	// the alternative call.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1000
	Message string `json:"message"`
}

// ToolOverride replaces the description text an MCP server reports for one of its
// tools, for servers whose own descriptions are wrong or misleading, and can reject
// arguments the server would refuse. The tool's name, parameters, and behavior are the
// server's own.
type ToolOverride struct {
	// Name is the tool the override applies to. A name the server does not list
	// is logged by the gateway and ignored.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	Name string `json:"name"`

	// Description replaces the tool description. Unset keeps the server's own.
	// +kubebuilder:validation:MaxLength=4000
	// +optional
	Description string `json:"description,omitempty"`

	// Parameters replaces parameter descriptions, keyed by parameter name.
	// +kubebuilder:validation:MaxProperties=32
	// +optional
	Parameters map[string]ToolParameterOverride `json:"parameters,omitempty"`
}

// ToolSmokeInput is a safe test call for one tool of the server. The fitness tool
// smoke (CrewFitnessSuite) makes this call through the crew's MCP gateway before any
// model runs and passes the tool when the call returns without an error. Declare an
// input only for a read-only tool: a tool with no input is checked for being listed
// and never called.
type ToolSmokeInput struct {
	// Name is the tool to call. A name the server does not list fails the smoke.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	Name string `json:"name"`

	// Arguments are the tool arguments of the call, by name, as text: the same
	// form an agent's call takes. Unset sends no arguments.
	// +kubebuilder:validation:MaxProperties=32
	// +optional
	Arguments map[string]string `json:"arguments,omitempty"`

	// Timeout is how long the call may take before the smoke fails the tool.
	// Defaults to 5s; the smoke caps it at 60s.
	// +optional
	Timeout *metav1.Duration `json:"timeout,omitempty"`
}

// KubemootImage names an image the operator takes from KubemootConfig
// spec.images, so an MCPServer can run a Kubemoot-built server without naming
// a version. Each value is the name of the KubemootConfig field it selects.
// +kubebuilder:validation:Enum=workspaceAccess;artifactAccess
type KubemootImage string

const (
	// KubemootImageWorkspaceAccess selects spec.images.workspaceAccess: the
	// MCP server over the discussion's workspace.
	KubemootImageWorkspaceAccess KubemootImage = "workspaceAccess"
	// KubemootImageArtifactAccess is the old name of workspaceAccess and selects the same
	// image. It is removed in the next release.
	// Deprecated: use KubemootImageWorkspaceAccess.
	KubemootImageArtifactAccess KubemootImage = "artifactAccess"
)

// IsolatedExecution runs the code a server executes apart from the server itself: in a second container of
// its pod that mounts none of the server's volumes and holds none of its Secrets. The server hands that
// container, over the pod's loopback, what each run may see. The image must provide the "runner" process,
// as the code-sandbox image does.
//
// The pod comes with its own egress NetworkPolicy, whatever the operator's egress mode: what
// spec.egress declares and the Kubernetes API server with clusterAccess, plus DNS when anything is
// declared, and nothing at all otherwise; not the tool gateway, the bus or any other server unless
// spec.egress declares it. It needs a CNI that enforces NetworkPolicy, and is not
// made when the operator's network policies are turned off altogether.
type IsolatedExecution struct {
	// ClusterAccess lets the executed code reach the Kubernetes API as serviceAccountName: that account's
	// token is mounted in the executing container only. False, no container of the pod has a token.
	// +optional
	ClusterAccess bool `json:"clusterAccess,omitempty"`

	// Resources of the executing container. Unset, it gets the same as the server's container.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

// MCPServerSpec defines the desired state of MCPServer
// +kubebuilder:validation:XValidation:rule="!has(self.isolatedExecution) || self.transport == 'http'",message="isolatedExecution needs transport http"
// +kubebuilder:validation:XValidation:rule="!has(self.callsTools) || !has(self.isolatedExecution)",message="callsTools cannot be set with isolatedExecution: a program shares the pod's network, which does not reach the gateway"
// +kubebuilder:validation:XValidation:rule="!has(self.callsTools) || !has(self.externalEndpoint)",message="callsTools needs pods the operator runs, not externalEndpoint"
// +kubebuilder:validation:XValidation:rule="!has(self.callsTools) || !has(self.serviceAccountName) || self.serviceAccountName != 'default'",message="callsTools needs an account of the server's own, never default"
// +kubebuilder:validation:XValidation:rule="!has(self.isolatedExecution) || !has(self.isolatedExecution.clusterAccess) || !self.isolatedExecution.clusterAccess || has(self.serviceAccountName)",message="isolatedExecution.clusterAccess needs serviceAccountName"
// +kubebuilder:validation:XValidation:rule="!has(self.isolatedExecution) || !has(self.registry) || ((!has(self.registry.authSecretRef) || size(self.registry.authSecretRef) == 0) && !has(self.registry.projectedToken) && (!has(self.registry.callerCredential) || self.registry.callerCredential.mode != 'Required'))",message="isolatedExecution takes no registry.authSecretRef, projectedToken or callerCredential mode Required: the operator makes the server's caller key"
// +kubebuilder:validation:XValidation:rule="(has(self.image) ? 1 : 0) + (has(self.externalEndpoint) ? 1 : 0) + (has(self.kubemootImage) ? 1 : 0) <= 1",message="image, externalEndpoint, and kubemootImage are mutually exclusive, set only one"
// +kubebuilder:validation:XValidation:rule="!has(self.registry) || !has(self.registry.callerCredential) || self.registry.callerCredential.mode != 'Required' || self.transport == 'http'",message="registry.callerCredential mode Required needs transport http"
type MCPServerSpec struct {
	// Description says in a sentence or two what the server is for, in words a person
	// reads in the dashboard and in a catalog. It is not shown to agents; agents see the
	// tool descriptions the server reports.
	// +kubebuilder:validation:MaxLength=500
	// +optional
	Description string `json:"description,omitempty"`

	// Image is the container image for the MCP server (for managed/private MCPs)
	// Exactly one of Image, KubemootImage, or ExternalEndpoint must be specified
	// +optional
	Image string `json:"image,omitempty"`

	// KubemootImage runs a Kubemoot-built image without naming a version: the
	// operator uses the matching image from KubemootConfig spec.images, which the
	// operator chart stamps from the release. Set it instead of Image, so a crew
	// written as plain manifests never pins or floats a tag. Re-resolved when the
	// KubemootConfig image changes, which rolls the server to the new image.
	// Exactly one of Image, KubemootImage, or ExternalEndpoint must be specified
	// +optional
	KubemootImage KubemootImage `json:"kubemootImage,omitempty"`

	// ExternalEndpoint is the URL of an external MCP server (for public/community MCPs)
	// Use this when connecting to pre-existing MCP servers without deploying them
	// Exactly one of Image, KubemootImage, or ExternalEndpoint must be specified
	// +optional
	ExternalEndpoint string `json:"externalEndpoint,omitempty"`

	// Command overrides the container entrypoint
	// +optional
	Command []string `json:"command,omitempty"`

	// Args are arguments passed to the MCP server
	// +optional
	Args []string `json:"args,omitempty"`

	// Transport specifies the MCP transport protocol (http, sse, stdio)
	// +kubebuilder:validation:Enum=http;sse;stdio
	// +kubebuilder:default=http
	// +optional
	Transport MCPTransport `json:"transport,omitempty"`

	// SecurityMode controls the pod security posture for the MCP server.
	// "relaxed" (default): no runAsUser/runAsGroup — required for Python/uv images
	// where the interpreter lives under /root/ (mode 700).
	// "strict": enforces restricted PSS (runAsNonRoot, runAsUser:1000) — use for
	// images that don't require root filesystem access (e.g., Node.js).
	// +kubebuilder:validation:Enum=relaxed;strict
	// +kubebuilder:default=relaxed
	// +optional
	SecurityMode MCPSecurityMode `json:"securityMode,omitempty"`

	// SecurityContext overrides fields of the MCP server container's security
	// context, on top of what securityMode sets (for example readOnlyRootFilesystem).
	// Fields left unset keep the securityMode values.
	// +optional
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`

	// ProxyInjection configures automatic mcp-proxy injection for stdio servers
	// When transport is stdio, the operator injects an mcp-proxy sidecar that
	// bridges HTTP/SSE ↔ stdio, allowing stdio-based MCP servers to work in Kubernetes
	// +optional
	ProxyInjection *ProxyInjectionConfig `json:"proxyInjection,omitempty"`

	// Port is the port the MCP server listens on (for http/sse transport)
	// +kubebuilder:default=3000
	// +optional
	Port int32 `json:"port,omitempty"`

	// Replicas is the number of MCP server instances
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=2
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`

	// Env is a list of environment variables for the MCP server
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// SecretRef references a secret containing environment variables
	// +optional
	SecretRef string `json:"secretRef,omitempty"`

	// SecretVolumes mounts secrets as files in the container
	// Use this for config files (talosconfig, kubeconfig), certificates, or other file-based credentials
	// +optional
	SecretVolumes []SecretVolume `json:"secretVolumes,omitempty"`

	// EmptyDirVolumes mounts empty directories to override/clear baked-in configs
	// Use this when MCP server images contain stale configs that conflict with in-cluster auth
	// +optional
	EmptyDirVolumes []EmptyDirVolume `json:"emptyDirVolumes,omitempty"`

	// ImageVolumes mounts the files of digest-pinned images, read-only, into the MCP server container
	// (not into sidecars). Use it to give a tool server files without rebuilding its image, such as a
	// toolbox of programs for the code sandbox. It needs Kubernetes 1.35 or later with containerd 2.1
	// or CRI-O 1.31.
	// +kubebuilder:validation:MaxItems=16
	// +listType=map
	// +listMapKey=mountPath
	// +optional
	ImageVolumes []ImageVolume `json:"imageVolumes,omitempty"`

	// Sidecars are additional containers to run alongside the MCP server in the
	// same pod, rendered as modern native sidecars (initContainers with
	// restartPolicy=Always - the operator sets this regardless of what is
	// supplied). They share the pod's volumes (e.g. an EmptyDirVolume), so a
	// sidecar can stage data on a path the main container reads. Used by the
	// workspace-access materializer beside the no-network code sandbox.
	// +optional
	Sidecars []corev1.Container `json:"sidecars,omitempty"`

	// IsolatedExecution runs the code this server executes in a second container that never mounts the
	// server's volumes. Each emptyDirVolumes path exists there too, as that container's own empty volume.
	// Secret volumes, secretRef and sidecars stay with the server; imageVolumes are mounted in both. The
	// server's env value SANDBOX_CONFINEMENT=off turns it off.
	// +optional
	IsolatedExecution *IsolatedExecution `json:"isolatedExecution,omitempty"`

	// Resources defines the resource requirements for the MCP server
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// Capabilities is a list of capabilities this MCP server provides
	// +optional
	Capabilities []string `json:"capabilities,omitempty"`

	// HealthPath is the HTTP path for health checks
	// If not specified, TCP probes are used instead (suitable for MCP servers
	// that don't expose a health endpoint or use streaming protocols)
	// +optional
	HealthPath string `json:"healthPath,omitempty"`

	// ReadinessPath is the HTTP path for readiness checks
	// If not specified, uses HealthPath or TCP probes if HealthPath is also not set
	// +optional
	ReadinessPath string `json:"readinessPath,omitempty"`

	// CallsTools names the tools this server calls on its crew's MCP gateway, each "server/tool" or a
	// bare tool name one server offers. The server's pods are given a token for the gateway, mounted at
	// the path KUBEMOOT_GATEWAY_TOKEN_FILE names, which they send as "Authorization: Bearer" on every
	// request, and may call exactly these tools. Without serviceAccountName the operator makes the
	// server an account of its own; an account named there must be one no agent uses. The gateway's own
	// tools (search_tools, load_tools) are usable only when named here.
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +optional
	CallsTools []string `json:"callsTools,omitempty"`

	// ServiceAccountName is the Kubernetes service account for the MCP server pods
	// Required for MCP servers that need cluster access (e.g., kubernetes-mcp-server)
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// RuntimeClassName is the Kubernetes RuntimeClass the MCP server's pod runs under, for
	// example gvisor. Unset or empty, the pod sets no runtimeClassName and uses the node's
	// default runtime. The named RuntimeClass and the runtime behind it (such as gVisor on the
	// nodes) are installed by the cluster owner; while the class does not exist the operator
	// holds the Deployment and reports RuntimeClassAvailable=False in status.conditions.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9.]*[a-z0-9])?)?$`
	// +optional
	RuntimeClassName *string `json:"runtimeClassName,omitempty"`

	// Registry configures how this MCPServer is registered with MCPGateways
	// +optional
	Registry *RegistryConfig `json:"registry,omitempty"`

	// ToolOverrides replaces tool and parameter descriptions in the tool list the
	// gateway serves to agents. Sent to the gateway on registration; ignored by
	// gateway implementations other than the Kubemoot gateway.
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	// +optional
	ToolOverrides []ToolOverride `json:"toolOverrides,omitempty"`

	// SmokeInputs declares safe test calls for the fitness tool smoke: each lists a
	// read-only tool and the arguments to call it with. The smoke runs first in every
	// CrewFitnessSuite and stops the suite when a call fails. Tools with no entry are
	// only checked for being listed. Never declare a tool that changes anything.
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	// +optional
	SmokeInputs []ToolSmokeInput `json:"smokeInputs,omitempty"`

	// Egress declares where this server may connect (hosts, address ranges, the API
	// server). When the operator generates network policies, a server that sets it is
	// restricted to the defaults plus this list; a server without it is not restricted. A server with
	// isolatedExecution is restricted in every egress mode, with or without this list.
	// +optional
	Egress *EgressRules `json:"egress,omitempty"`
}

// RegistryStatus tracks registration state with an MCPGateway
type RegistryStatus struct {
	// GatewayName is the name of the MCPGateway this server is registered with
	GatewayName string `json:"gatewayName"`

	// GatewayNamespace is the namespace of the MCPGateway
	GatewayNamespace string `json:"gatewayNamespace"`

	// Registered indicates successful registration with the gateway
	Registered bool `json:"registered"`

	// LastRegistration is when the server was last registered
	// +optional
	LastRegistration *metav1.Time `json:"lastRegistration,omitempty"`

	// Error contains the last registration error (if any)
	// +optional
	Error string `json:"error,omitempty"`
}

// MCPTool represents a tool provided by the MCP server
type MCPTool struct {
	// Name is the tool name
	Name string `json:"name"`

	// Description describes what the tool does
	// +optional
	Description string `json:"description,omitempty"`
}

// MCPServerStatus defines the observed state of MCPServer
type MCPServerStatus struct {
	// Phase is the current lifecycle phase (Pending, Deploying, Ready, Error)
	Phase string `json:"phase,omitempty"`

	// Image is the image the server's Deployment runs: spec.image, or the
	// KubemootConfig image spec.kubemootImage resolved to. Empty for an
	// external server.
	// +optional
	Image string `json:"image,omitempty"`

	// Ready indicates if the MCP server is ready to accept connections
	Ready bool `json:"ready,omitempty"`

	// Endpoint is the service endpoint for connecting to the MCP server
	Endpoint string `json:"endpoint,omitempty"`

	// Replicas is the current number of ready replicas
	Replicas int32 `json:"replicas,omitempty"`

	// AvailableReplicas is the number of available replicas
	AvailableReplicas int32 `json:"availableReplicas,omitempty"`

	// Tools is the list of tools discovered from the MCP server
	// +optional
	Tools []MCPTool `json:"tools,omitempty"`

	// Capabilities is the list of discovered capabilities
	// +optional
	Capabilities []string `json:"capabilities,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Discoverable indicates if this server is registered with at least one gateway
	// +optional
	Discoverable bool `json:"discoverable,omitempty"`

	// RegisteredWith lists gateways this MCPServer is registered with
	// +optional
	RegisteredWith []RegistryStatus `json:"registeredWith,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=mcp
// +kubebuilder:printcolumn:name="Image",type=string,JSONPath=`.status.image`,priority=1
// +kubebuilder:printcolumn:name="Transport",type=string,JSONPath=`.spec.transport`
// +kubebuilder:printcolumn:name="Security",type=string,JSONPath=`.spec.securityMode`
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=`.status.availableReplicas`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=`.status.endpoint`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MCPServer is the Schema for the mcpservers API
type MCPServer struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MCPServerSpec   `json:"spec,omitempty"`
	Status MCPServerStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// MCPServerList contains a list of MCPServer
type MCPServerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MCPServer `json:"items"`
}

func init() {
	registerTypes(&MCPServer{}, &MCPServerList{})
}
