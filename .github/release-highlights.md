<!-- release: 0.99.0 -->
Kubemoot runs anywhere and has a hardened production profile. Upgrading from the last release takes a few steps: read the breaking changes first.

### Breaking changes

- Network policies are now on: on a CNI that enforces `NetworkPolicy`, ingress to crew namespaces is restricted. A Gateway API proxy outside Cilium needs its namespace in `security.networkPolicies.trustedIngressNamespaces`, and a render without cluster access (`helm template`, Argo CD) needs `security.networkPolicies.apiServerAddresses`. `security.networkPolicies.enabled=false` turns them off.
- The default install mode, `global.mode=demo`, opens access that was closed: the scheduling crew's Moot accepts anonymous callers, the dashboard (when enabled) is readable without signing in, and `system:masters` is bound to the cross-person conversation and bus break-glass roles. To keep it closed, set `global.mode=production` (read the hardened production profile first: with the liaison on, it needs a caller check).
- Apply this release's CRDs before upgrading the operator, because `helm upgrade` leaves CRDs as they are: `helm show crds oci://ghcr.io/kubemoot/charts/kubemoot-operator --version <version> | kubectl apply --server-side --force-conflicts -f -`. Flux with `upgrade.crds: CreateReplace` does this itself. The new CRDs drop removed fields, so change your manifests to the new fields, listed below, in the same step.
- Upgrade the operator before the `kubemoot-vllm` chart. The chart needs vLLM 0.18 or later.
- An upgrade removes the retired `AgentPolicy`, `ModelGroup` and `RerankModel` CRDs when they hold no objects. If objects remain, delete them, then run `kubectl delete crd <name>`.
- `RerankModel` and `RAGSource.spec.rerank` are removed. Take them out of your manifests. Reranking is now the operator setting `featureGates.rerank`, off by default.
- A `CrewArchetype` now holds how a crew deliberates, and `panel` replaces `consent-3`. `consent-3-unratified` and the `MootArchetype` fields `phases`, `signals`, `recheck`, `review`, `ratify` and `stateMachine` are removed. Move your own archetypes to `CrewArchetype`, name one in `Crew.spec.archetype.name`, remove `consent-3` from any Moot, drop `CrewSchedulingPolicy.spec.archetypeRef`, and rename the chart value `archetypes.consent3.review.when` to `archetypes.panel.review.when`.
- `CrewSchedulingPolicy.spec.crewRef` is removed. Name the policy from the crew with `Crew.spec.schedulingPolicyRef`.
- `MCPGateway` discovery, `MCPQualityPolicy` and `MCPCatalog` ask a crew, not an agent. Replace `discovery.agentEndpoint`, `considering.agentRef` and `spec.agentRef` with `crewRef`.
- Agent instructions come from markdown prompt files that the operator chart ships. A `PromptModule` of yours that changes the placeholders, markers or required fields of one of those files is refused.
- The MCP gateway no longer converts mistyped tool arguments. The tool server's own error reaches the agent. Nothing to change.
- A discussion no longer stops at three re-engaged agents; each agent is re-engaged once at most. Nothing to change.
- Asking for help from outside a crew is new in this release, so the other breaking changes to it in the list below need no action.

### New

- Install mode: `global.mode=production` sets the hardened security defaults in one choice.
- Tool calls can be authorized per call at the gateway (`toolGateway.enabled`, off by default).
- Kubemoot images run on arm64 as well as amd64.
- A crew can ask for help from outside, and crews of a Moot can ask each other as peers (off by default).
- Moots gain crew lifecycle (standing or ephemeral), a crew pool, limits and a token and accelerator budget.
- Crew agents can read the cluster through a sandboxed shell, with extra tools mounted from digest-pinned images.
- The dashboard shows every Kubemoot kind and each agent's prompt by layer.

### Fixed

- A single-instance vector store no longer blocks a node drain.
- A crew keeps its facts and storage until it is gone. A Moot that was refused storage before 0.99 because NATS had no room is not marked as such, so deleting it still waits until NATS has room.
- A new crew has its tools as soon as its gateway and tool server can be reached.
- A deleted agent goes away and gets no new workloads.
- A vLLM server finishes its running requests when stopped, wakes with its models loaded, and is measured again when its context window changes.
- An agent that found nothing usable is no longer reported as an outage.
- The dashboard lists each conversation only under its own Moot and crew.

### Faster

- Prompts put their stable parts first, so a model server can reuse its prompt cache.
