---
title: "Network policies"
weight: 56
description: "How the operator generates NetworkPolicy objects for a crew: default-deny ingress, an allow for each tool server, and outbound rules for the workloads that declare them."
---

A tool server does not check who calls it. The MCP bridge in front of a stdio server
accepts any connection, so the network is the only gate. When you turn the feature on, the
operator generates the policies that make the crew's gateway the only caller of each tool
server, and it can limit where a tool server or an agent connects to.

Kubemoot builds no policy engine for this. It writes standard `NetworkPolicy` objects, and
`CiliumNetworkPolicy` objects where the cluster runs Cilium and a rule needs something a
`NetworkPolicy` cannot say.

## Turn it on

The feature is on by default, in both [install modes](../../operating/hardened-production-profile/). It is a chart value on the operator chart, and `enabled: false` turns it off:

```yaml
security:
  networkPolicies:
    enabled: true   # the default
```

The cluster needs a CNI that enforces `NetworkPolicy`. The value is cluster-wide: a crew
author cannot turn it off for one crew, so a crew cannot weaken a platform policy. The full
list of values is in the [KubemootConfig and chart guide](../../reference/kubemootconfig-guide/#network-policies).

The production profile adds two chart-rendered policies outside the crew namespaces: one on the NATS server's monitoring port 8222 and one on the `kubemoot-vllm` model server pod (see [the hardened production profile](../../operating/hardened-production-profile/)). With the flag off the operator creates none of the `km-...` objects below. When you turn it
off after it was on, the operator deletes the objects it generated and nothing else. One
policy does not depend on the flag: every MCP gateway gets its `<gateway>-admin` policy, so
a gateway's tool port is never open to every pod (see [Who may call a gateway](#who-may-call-a-gateway)).

## What the operator generates

Every generated object is named `km-...`, carries the label
`kubemoot.ai/generated-by: network-policy`, and has an owner reference to the object it
was generated for, so deleting that object deletes its policies. The operator never changes
or deletes a policy that lacks the label. If a hand-written policy already has the name the
operator wants, the operator reports an error and leaves it alone.

| For | Objects | Why |
|-----|---------|-----|
| Each crew namespace (a namespace that holds at least one `Crew`; the operator labels it `kubemoot.ai/crew`) | `km-default-deny`, `km-crew-internal` | Every pod refuses ingress unless a policy admits it. The pods of the namespace, the operator, and the metrics scraper may reach every pod that is not a tool server or a tool gateway. |
| Each MCPServer with a pod | `km-mcp-<name>-ingress` | Only the crew's gateway, the operator and the indexer of the server's own tool index reach the server, on the port its Service exposes (the bridge port for a stdio server). A shared server in the operator namespace admits the gateway of every namespace that holds a `Crew`. |
| Each MCPGateway | the `<gateway>-admin` policy (created for every gateway, with the flag on or off) | The tool port admits the crew's namespace, the operator, and the metrics scraper when the chart names one, instead of every pod. The admin port stays operator only. |
| Each MCPGateway that fronts an external MCPServer (`spec.externalEndpoint`) | `km-gateway-<name>-egress`, and on Cilium the same name with `-fqdn` | Outbound rules derived from the external servers, described in [A gateway's outbound traffic](#a-gateways-outbound-traffic). |
| Each Moot (its door) | `km-moot-door-gateway-ingress`, and on Cilium `km-moot-door-gateway-entities` | Callers from outside the namespace reach the gateway on port 8080: the namespaces in `spec.door.network.allowedIngress`, the Gateway API proxy, and the API server's service proxy used by `kubectl ask`. kmoot reaches the gateway by a port-forward through the kubelet and needs no entry here. |
| Each MCPServer or Agent with `spec.egress` | `km-mcp-<name>-egress` or `km-agent-<name>-egress`, and on Cilium the same name with `-fqdn` | Outbound rules, described below, with egress mode `Declared`. |
| Each MCPServer with `spec.isolatedExecution` | `km-mcp-<name>-egress` | In every egress mode: what `spec.egress` declares and the API server with `clusterAccess`, plus name resolution when either is there; nothing otherwise. Its programs share the pod's network; see [Code sandbox](../code-sandbox/#network-rules). |

An MCPServer with `externalEndpoint` has no pod and gets no policy.

**The tool index's indexer.** When an MCPServer's registry is on (`spec.registry`), the operator makes a RAGSource,
`<server>-tools`, whose indexer Job reads the server's tools from its Service. That Job's pods run in the
server's namespace with the labels `app.kubernetes.io/component: indexer` and `kubemoot.ai/ragsource: <server>-tools`,
and the server's policy admits exactly those pods: the component and the RAGSource label together, in the policy's own
namespace, never every indexer. The port is the one the Service exposes, the same one the tool index is given as the
server's address. This holds for a server in a crew namespace and for a shared server in the operator namespace. An
MCPGateway's tool index reads external registries (outbound traffic, which the indexer's Job is not limited in), so its
indexer needs no ingress rule.

Every namespace that holds at least one `Crew` gets the baseline, whichever way the `Crew`
was created: from a crew chart, with `kubectl apply`, or by the operator chart (the
scheduling crew in `kubemoot-scheduling`). A namespace without a `Crew` gets nothing, and
the operator removes the baseline it generated when the last `Crew` there is deleted (a
`Crew` that is still being finalized counts until it is gone). The operator watches `Crew`
creation and deletion, so this follows the event and not a timer. Hand-written policies are
never touched.

### Who sets the `kubemoot.ai/crew` namespace label

The label is how a `NetworkPolicy` selects the namespaces that hold a `Crew`: the policies
of shared tool servers in the operator namespace, and anything you write, select on it. With
the feature on, the operator keeps it equal to the set of namespaces that hold a `Crew`:

- When a `Crew` exists in a namespace without the label, the operator sets it (the value is
  the name of the first `Crew`) and records that it did so in the namespace annotation
  `kubemoot.ai/crew-label-by: kubemoot-operator`.
- A namespace that already has the label is left alone, so a crew chart that sets it, or
  several `Crew` objects from different sources, never make the value change back and forth.
- When the last `Crew` is deleted, the operator removes the label only if it set it (the
  annotation, or the `app.kubernetes.io/managed-by: kubemoot-operator` label that earlier
  releases used). A label a person or a crew chart set stays, and a managed-by label that
  belongs to another tool, such as Helm, is not touched.
- The system namespaces and the operator's own namespace are never labeled.

With the feature off the operator labels no namespace. The label is bookkeeping: it is never
consent to delete a namespace, which only a Moot does.

The operator's own namespace is not covered by the generated default-deny. Tool servers
there are protected one by one by their `km-mcp-<name>-ingress` policy.

### Who may call a gateway

A crew's MCP gateway serves every tool of the crew on its tool port (8080 by default), and
the tools act with the credentials of their tool servers. The `<gateway>-admin` policy
therefore admits only:

- the pods of the crew's own namespace (the agents and the coordinator, which find the
  gateway in their namespace);
- the operator's namespace (registration, and the operator's own checks);
- the metrics scraper, when `security.networkPolicies.metricsScraper` names one.

It is a plain `networking.k8s.io/v1` `NetworkPolicy`, so it works on any CNI that enforces
policy, with no Cilium type. The dashboard, the crew liaison, and the fitness judge do not
call a tool gateway: the dashboard reads the Kubernetes API and the message bus, the
liaison calls the discussion gateway, and the judge runs in the crew's own namespace or
the operator's.

A pod in another namespace that must use a crew's tools needs an allow policy you write in
the crew namespace, selecting the gateway pods (`app.kubernetes.io/component: mcp-gateway`).
Policies add up, so yours widens the generated one for exactly the callers you name.

Upgrading from a release that opened the tool port to every pod changes only this: the
operator rewrites the policy of each gateway at its next reconcile, which happens when it
starts. A cluster that does not enforce `NetworkPolicy` is unaffected.

### The tool authorization proxy

With `toolGateway.enabled` (see [per-call tool authorization](../../reference/mcpgateway-guide/#per-call-tool-authorization)), each MCPGateway also gets an agentgateway proxy in its namespace. The network policies are the same in demo and production mode, because the operator renders them with the proxy and they do not follow `global.mode`:

- Tool authorization needs a CNI that enforces `NetworkPolicy`. The gateway behind the proxy trusts a caller header that any pod able to reach its tool port could send; only the policy below keeps every pod but the proxy off that port. Without enforcement the check can be gone around.
- The proxy's pods carry their own component label, `app.kubernetes.io/component: tool-proxy`, so the policies written for the crew gateway's pods (`km-mcp-<name>-ingress`, which admits the gateway to each tool server, and the credential lease port) do not admit the proxy. The namespace's `km-crew-internal` policy covers it like any other pod, and the agents' own egress names the proxy's pods (the proxy's label) in place of the gateway once the proxy is in force.
- All of this switches on only when the proxy's objects are applied (`ToolAuthzReady` is `True`); before that the policies are those of a crew without the proxy.
- `<gateway>-admin` also changes: the tool port admits the proxy's pods (and the operator and metrics scraper), no longer the crew's own pods, so the proxy is the only way an agent reaches a tool.
- `<gateway>-tools-ingress` admits the pods of the crew's own namespace to the proxy, the way the `<gateway>-admin` policy does for the tool port. It holds where the namespace's baseline policy is not generated, and `km-crew-internal` admits the same pods once it is. A caller in another namespace needs a policy you write.
- `<gateway>-jwks` admits the proxy's pods and agentgateway's controller (the one that fetches the signing keys and hands them to the proxy) to the JWKS proxy, on its one port.

The proxy takes its configuration from the agentgateway controller over xDS, which runs in the operator's namespace; that namespace has no default-deny policy. The proxy's outbound traffic is not restricted by an egress policy today.

### What this means for your own pods

`km-default-deny` applies to every pod in a crew namespace, including pods Kubemoot did not
create, such as a web server that fronts the crew. Those pods need their own allow policy
for the callers they expect. The pods of the namespace can reach each other through
`km-crew-internal`, but a caller from another namespace, or from the Gateway API proxy,
needs a policy you write (or, for a crew's discussion gateway, `spec.door.network.allowedIngress`).

Probes from the kubelet come from the node. Most CNIs, including Cilium, always allow them.
A CNI that blocks node-to-pod traffic needs a rule for the node, which Kubemoot does not
generate.

## Outbound rules

Outbound rules apply only to a workload that sets `spec.egress`, and only when the chart sets
`security.networkPolicies.egress.mode: Declared`. A workload without `spec.egress` is not
restricted, so turning the mode on cannot break a working crew. One workload is restricted in either
mode: an MCPServer with `spec.isolatedExecution`, whose pod runs programs an agent writes
([Code sandbox](../code-sandbox/#network-rules)).

A workload with `spec.egress` may reach:

- DNS (the chart value `dns` says where it runs).
- For an Agent: the message bus, the crew's MCP gateway, every model server the agent can be
  placed on, the query service of each RAG source in its `spec.ragSources`, the crew resume
  query service when it is the coordinator, the placement service, and the telemetry
  collector. The operator reads these from the same settings it gives the agent, so a crew
  author never lists them.
- What `spec.egress` declares: `allowedServices` for Services inside the cluster,
  `allowedHosts` and `allowedCIDRs` for destinations outside it, `ports` (default 443) for
  those hosts and ranges, `bus: true` for a tool server that uses the message bus, and
  `apiServer: true` for a tool server that talks to the Kubernetes API server.

Everything else is blocked.

### The message bus for a tool server

An agent always reaches the bus. A tool server reaches it only when its `egress` sets
`bus: true`. The operator does not guess which tool servers use the bus: the bus carries no
limit on subjects at the network layer, so reaching it is a capability, and a tool server
that does not need it (a Proxmox or Prometheus tool) should not have it. The address is the
one the operator itself is configured with (the chart value `nats.url`), so a crew never
writes it and a move of the bus changes one value.

```yaml
spec:
  egress:
    bus: true
```

### Services inside the cluster

A destination inside the cluster is declared as a Service, not as a host name:

```yaml
spec:
  egress:
    allowedServices:
      - namespace: observability
        name: kube-prometheus-stack-prometheus
        ports: [9090]
```

The operator reads the Service and writes a standard `NetworkPolicy` rule for the Service's
namespace and pod selector, on the port its pods listen on (the target port, because
Cilium and kube-proxy translate a Service address to a pod before policy applies, so a rule
on the Service port or on a name would not match). Because the rule is plain
`NetworkPolicy`, it behaves the same on every CNI. `namespace` defaults to the workload's
own; empty `ports` allows every TCP port of the Service.

A Service that does not exist, has no pod selector, does not list a requested port, or has a
named target port with no endpoint yet gets no rule, and the workload reports
`EgressEnforced: False` with reason `ServiceNotResolved` and the reason in the message. The
operator watches Services, so the rule appears when the Service does. A Service without a
pod selector cannot be turned into pods; declare its addresses with `allowedCIDRs`.

The query services and the placement service of an agent are read the same way. The query
services are the ones the operator hands the agent as endpoints: one per RAG source in
`spec.ragSources`, and for the coordinator the crew resume query service
(`KUBEMOOT_RESUME_SEARCH_ENDPOINT`). A query service the agent is not configured with gets no
rule. Each query service rule uses the port of its real Service (the RAGSource's
`spec.queryService.port`, default 8000); the placement service is part of every install (chart value
`placementService`), and an agent gets an allow for it while a Service exists behind the
URL in the KubemootConfig.

### A gateway's outbound traffic

An MCPServer with `spec.externalEndpoint` has no pod: the crew's MCP gateway makes the call
to it, and holds the credential. A gateway has no `egress` field to fill in, so when egress
mode is `Declared` the operator derives the gateway's outbound rules from the servers it
fronts:

- For each external server whose `externalEndpoint` is an `http` or `https` URL, the host
  and the port of that URL (the scheme's port when the URL has none: 80 or 443). Nothing
  broader: no other port on the host, no wildcard, no other host.
- DNS, as for every restricted workload.
- The pods and port of each in-cluster MCPServer the gateway fronts, the same pods and port
  the server's own ingress policy admits the gateway to. These stay as they are today.
- The gateway's other calls: the database of a ContextForge gateway
  (`spec.contextForge.databaseURL`), and the query service of its tool index.
  They follow the same host rule as an `externalEndpoint` (below). A URL with no port uses
  the scheme's port (`postgres` and `postgresql` 5432), and a
  URL whose port cannot be determined is reported as `EndpointInvalid`, not dropped. A file
  database such as `sqlite:///./mcp.db` makes no network call and adds nothing.
- The calls a Kubemoot gateway makes with the asking person's own token, when a server it
  fronts sets `registry.callerCredential` with mode `Required`: the lease port (8081) of the
  discussion gateway pods of the namespace's one crew that keeps tokens (the pods labeled
  `kubemoot.ai/credential-lease`, the same pods `km-crew-<crew>-gateway-lease` admits the
  gateway to), and the host and port of each `onForbidden` endpoint of such a server, by the
  same host rule as an `externalEndpoint`. A loopback `onForbidden` endpoint needs no rule.
  With no such server, or with no crew or more than one crew that keeps tokens, the gateway
  gets no rule to the lease port. The lease rule is a NetworkPolicy rule on every CNI.
- An `externalEndpoint` host is a Service inside the cluster only when it is a single label
  (a Service in the gateway's namespace) or has the form `name.namespace.svc` or
  `name.namespace.svc.<cluster domain>`. A two-label name such as
  `helm-reference-query.crew-a` is a cluster Service when a Service of that name exists in that
  namespace, and gets a rule for that Service's pods; otherwise (`example.com`,
  `x.kube-system`) it is a host outside the cluster and gets a host rule. Every other name is a
  host outside the cluster. A named Service that does not exist gets no rule, is logged and
  reported in the EgressEnforced condition, and the rule appears when the Service is created.
  When a Service named by a two-label host is deleted, the rule goes away and the host is read
  as a host outside the cluster. An address literal is allowed as a single address, a trailing
  dot and letter case in the host are ignored, and a URL with no port uses the scheme's port.

A gateway that fronts no external server declares nothing and is not restricted, as for any
workload without `spec.egress`. A gateway that does front one is restricted to the list
above, so the operator rewrites its policy whenever an MCPServer it fronts is added, removed,
or has its endpoint changed, and whenever a crew of the namespace starts or stops keeping
tokens.

An endpoint that is not an `http` or `https` URL with a usable host name or address and
port gets no rule. The gateway reports it, and the rest of the list still applies:

```yaml
status:
  conditions:
    - type: EgressEnforced
      status: "False"
      reason: EndpointInvalid
      message: 'not enforced: MCPServer crew-a/oreilly-mcp externalEndpoint: "ftp://x" must be an http or https URL'
```

The host rules follow the table below: Cilium enforces the host, and any other CNI allows the
internet outside the cluster's private ranges on the endpoint's ports and reports
`FQDNNotSupported`.

### Host names and the CNI

A `NetworkPolicy` can name an address range but not a host name. What happens to
`allowedHosts` depends on the CNI:

| | Any CNI that enforces NetworkPolicy | Cilium |
|---|---|---|
| Ingress policies (default-deny, tool server, gateway tool port) | Enforced | Enforced |
| Gateway API proxy and API server proxy (`kubectl ask`) to the discussion gateway | Enforced from `trustedIngressNamespaces` and `controlPlaneCIDRs` | Enforced with no setting: entities `ingress`, `kube-apiserver`, `remote-node` |
| Outbound to address ranges, namespaces, and pods | Enforced | Enforced |
| Outbound to the API server | Enforced from the `kubernetes` EndpointSlice | Enforced with the `kube-apiserver` entity |
| Outbound to a host name | Not enforceable | Enforced with `toFQDNs` and the DNS proxy |

When the cluster cannot enforce a host name, the operator still protects the cluster. The
workload may reach every address outside the private ranges (10.0.0.0/8, 172.16.0.0/12,
192.168.0.0/16, 100.64.0.0/10, link local, loopback, and the IPv6 equivalents) and outside the
pod and service ranges you list in `clusterCIDRs`, on the ports it declared. The tool works
and cannot reach other pods or services in the cluster. This is weaker than a host rule: any
internet address on those ports is reachable. The MCPServer or Agent reports it:

```yaml
status:
  conditions:
    - type: EgressEnforced
      status: "False"
      reason: FQDNNotSupported
```

`EgressEnforced` is `True` when every declared rule is enforced, and absent when the
workload declares no egress. A gateway reports it too, from the external servers it fronts. Cilium is found by the presence of the `CiliumNetworkPolicy`
kind when the operator starts, so restart the operator after installing Cilium. Set
`security.networkPolicies.cilium` to `on` or `off` to decide yourself.

A URL the operator hands an agent, such as a model server endpoint, is read as a cluster
Service when its host is `name.namespace` or `name.namespace.svc`, and as a name outside the
cluster otherwise. The rule uses the port in the URL; a Service whose port differs from the
port its pods listen on needs that pod port declared.

Hosts are matched as written. Cilium translates a Service to its pods before it applies
policy, so a host rule for a name inside the cluster may not match; declare in-cluster
destinations with `allowedServices` and keep `allowedHosts` for names outside the cluster.

Outbound to the API server needs no address from you. On Cilium the rule is the
`kube-apiserver` entity, limited to TCP 443 and the port that the `kubernetes` EndpointSlice
lists, so it does not admit every port of a control plane node. On any other CNI it is built from the `kubernetes` EndpointSlice in
the `default` namespace, which lists the control plane node addresses and port (for example
6443), not the Service address 10.96.0.1:443 that clients dial.

## The vector store

When the chart runs the installation's vector store as a CloudNativePG Cluster
(`kubemootConfig.vectorStore.cloudNativePG`), the same flag protects it. Only Kubemoot reaches it: the
chart renders an ingress `NetworkPolicy`, `<cluster>-ingress`, on the Cluster's pods, and the PostgreSQL port
(5432) is open to exactly these:

| From | Ports | Why |
|---|---|---|
| Pods labelled `kubemoot.ai/vector-store-client: "true"`, in any namespace | 5432 | The indexer Jobs, the query services (and so the gateway tool index) and the operator. The operator puts the label on every pod it makes that connects to the store |
| This release's operator | 5432 | It provisions each namespace's schema as the administrator |
| CloudNativePG's operator (`kubemootConfig.vectorStore.cloudNativePG.operator`) | 8000, 5432 | Its instance manager's status port, and PostgreSQL |
| The Cluster's own instances | 8000, 5432 | Replication and status |
| The metrics scraper (`security.networkPolicies.metricsScraper`), when one is named | 9187 | CloudNativePG's metrics, on the metrics port only |

A pod that is not Kubemoot's cannot open a connection to the store, whatever namespace it is in and
whatever login it holds. A label alone is not a credential: a pod still needs the namespace's role login, which
reads one schema. Where Cilium is installed (`security.networkPolicies.cilium` `auto` or `on`), the chart also
renders a `CiliumNetworkPolicy` that admits the kubelet's probes to the status port from the node, which a
`NetworkPolicy` cannot name. The clients' own egress is not restricted by these policies; the operator's egress
policies restrict only the workloads that declare `spec.egress`. A store you run yourself is outside the chart:
protect it with your own policy, admitting pods that carry `kubemoot.ai/vector-store-client=true` and the operator.

## What is not covered

- A mode that denies all outbound traffic unless declared (`Deny`) is a possible later
  option. The only egress mode today is `Declared`.
- The RAG indexer and fitness Jobs are not restricted.
- Control per host and per HTTP path is outside what a `NetworkPolicy` or a host rule can
  express. It belongs to a gateway that sees the request.
- The operator namespace has no generated default-deny.

## Example

A mail tool that may reach one provider:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPServer
metadata:
  name: mail
spec:
  image: registry.example.com/mail-mcp:1.0
  port: 3000
  egress:
    allowedHosts: ["smtp.example.com"]
    ports: [587]
```

With the flag on, the operator creates `km-mcp-mail-ingress` (only the crew gateway and the
operator reach port 3000) and `km-mcp-mail-egress` (DNS, plus the provider: a host rule on Cilium,
the internet fallback elsewhere).

List what the operator generated:

```bash
kubectl get networkpolicy,ciliumnetworkpolicy -A -l kubemoot.ai/generated-by=network-policy
```

These controls are one part of how a crew resists injected instructions. The
[Crew threat model](../crew-threat-model/) shows where each one acts and what remains
undefended.
