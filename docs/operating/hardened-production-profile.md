---
title: "The hardened production profile"
description: "Install Kubemoot with global.mode=production: what each default changes, what it costs, and how to grant the access a person needs."
weight: 3
---

Kubemoot installs in one of two modes, chosen once with `global.mode`:

- **`demo`** (the default) is for the quickstart and a first look. It favors getting started: the installer holds the audited cross-person roles, a Moot accepts anonymous callers, the dashboard can be read without signing in.
- **`production`** is the hardened profile for a security team. Every grant a person does not need to use Kubemoot ships unbound, and every listener that trusted a caller by its network position now asks who the caller is.

Tool calls are not among what demo mode relaxes: in both modes a tool gateway serves only a verified caller ([Who may call the tool port](../../reference/mcpgateway-guide/#who-may-call-the-tool-port)).

The profile has no other modes. A setting the mode does not cover keeps its own default, and every setting the mode touches stays overridable on its own: **an explicit value wins over the mode**, in both directions.

```bash
helm upgrade --install kubemoot-operator \
  oci://ghcr.io/kubemoot/charts/kubemoot-operator \
  --namespace kubemoot --create-namespace \
  --set global.mode=production \
  --set liaison.auth.kubernetesTokens=true
```

The key sits under `global` because the dashboard subchart and the separate `kubemoot-vllm` chart read the same one. Install `kubemoot-vllm` with the same `--set global.mode=production`; the operator chart cannot reach a release it did not install. `kubectl kmoot install --mode production` sets it for the charts it installs.

## What the mode sets

| Setting | demo | production |
|---|---|---|
| Cross-person conversation roles (`kubemoot-conversation-reader`, `kubemoot-conversation-controller`) | bound to `access.subjects` | shipped, unbound |
| Break-glass `BusAccess` role | bound to `access.subjects` | shipped, unbound |
| A Moot's `allowAnonymous` (the scheduling crew's Moot, `schedulingCrew.allowAnonymous`) | on | off |
| Dashboard anonymous read-only viewing (`dashboard.auth.anonymousReadOnly`) | on | off |
| Dashboard crew namespace discovery (`dashboard.rbac.crewNamespaceDiscovery`) | on | off |
| Dashboard trusted proxy (`dashboard.auth.trustedProxy.enabled`) | off | off |
| Liaison `/mcp` caller check (`liaison.auth.kubernetesTokens`) | off | on, and a render without a token or Kubernetes token check fails |
| Kubemoot's generated network policies (`security.networkPolicies.enabled`) | on | on |
| Network policy on NATS monitoring port 8222 (`security.networkPolicies.natsMonitoring.enabled`) | off | on |
| Network policy on the model servers (`networkPolicy.enabled` in `kubemoot-vllm`) | off | on |
| Shared catalog read for every signed-in person (`catalog.readableByAuthenticated`) | on | on |
| Person memory | off | off |
| Bus credential lifetime (30 days) | unchanged | unchanged |

Both modes keep the bus credential lifetime. Shortening it needs credential rotation first and is a separate change.

## What each production default costs, and how to grant the access

**Conversation roles unbound.** Nobody can read or stop another person's conversation, from `kubectl kmoot conversation ... --all` or the dashboard's **Everyone's conversations**. Each person still sees their own. To grant an operator the audited right, bind the roles you want, in one namespace with a RoleBinding or everywhere with a ClusterRoleBinding. Every use is audited and needs a stated reason.

```bash
kubectl create clusterrolebinding ops-conversations \
  --clusterrole=kubemoot-conversation-reader --group=platform-operators
# add kubemoot-conversation-controller to let them stop, pause, resume and delete
```

Or set `access.subjects` and `access.conversations.bind=true` so the chart binds both roles for you.

**Break-glass unbound.** Nobody can create a `BusAccess`. Bind `<release>-kubemoot-operator-bus-breakglass` to the people who may troubleshoot a namespace's bus (for example `kubectl create clusterrolebinding ops-bus --clusterrole=kubemoot-operator-bus-breakglass --group=platform-operators`; the name carries your release name). `access.breakGlass.bind=true` binds `access.subjects`. The credential it yields lives at most an hour and every issue is an Event and a log line; see [the bus](../bus-accounts/).

**No anonymous Moot callers.** A caller must present a verified identity: a Kubernetes token with `get` on the Crew, an OpenID Connect ID token or a declared service token ([Who is asking](../../concepts/who-is-asking/)). `kubectl kmoot` and the dashboard already do. A script that reached the scheduling crew without a token now needs one. A Moot you write yourself sets its own `spec.door.access.allowAnonymous`; `kubectl kmoot install --mode production` applies the hello Moot with it off.

**Dashboard signs everyone in.** A visitor sees nothing before pasting a Kubernetes token, and the dashboard's own read-only ClusterRole is not created. People see the namespaces their own RBAC lets them list: with `dashboard.rbac.crewNamespaceDiscovery` off, the dashboard cannot list Crews cluster-wide on a person's behalf, so give each person `get` on Crews in their namespaces (a `view` RoleBinding does it). The dashboard's trusted proxy is off. Setting `dashboard.auth.oidc.enabled` renders oauth2-proxy and turns the trusted proxy on; that is your explicit choice, so list the proxy's addresses and block every other way in with a NetworkPolicy ([the dashboard](../dashboard/)).

**Liaison requires a caller check.** The liaison's `/mcp` no longer relies on an edge such as Cloudflare Access alone. By default it checks each caller's Kubernetes bearer token (a TokenReview), and the token goes on to the crew's gateway so the crew sees who is asking. An MCP client then needs a token: `kubectl create token` for a service account, or a person's own. To keep a shared token instead, set `liaison.auth.kubernetesTokens=false` together with `liaison.auth.token` or `liaison.auth.existingSecret`. With neither, the chart refuses to render.

**NATS monitoring port closed.** The NATS server's HTTP monitoring port 8222 has no authentication. The chart renders a NetworkPolicy in the NATS namespace (read from `nats.url`) that admits 8222 only from the NATS namespace's own pods, this release's operator and dashboard, and anything you list in `security.networkPolicies.natsMonitoring.allowFrom`; every other NATS port is as open as before. A monitoring agent outside the release (a Prometheus that scrapes 8222 directly) goes in `allowFrom`. The chart writes this policy into the NATS namespace, so the identity that installs the operator chart needs the right to create NetworkPolicies there (the quickstart's cluster admin has it; give another installer a Role in that namespace, or turn the policy off with `security.networkPolicies.natsMonitoring.enabled=false` and write your own). The NATS server's pods are matched by `natsMonitoring.podLabels` (the upstream chart's `app.kubernetes.io/name: nats`).

**Model servers admit only Kubemoot.** vLLM has no authentication. With the mode on, the `kubemoot-vllm` chart renders a NetworkPolicy on its pod that admits the model ports from pods in namespaces that hold crews (label `kubemoot.ai/crew`), from the operator chart's pods in any namespace, and from `networkPolicy.allowFrom` (add your Prometheus namespace there). A client of your own that called the server directly is refused until you add it. The chart covers the `kubemoot-vllm` release only: a model server you run another way (Ollama, a remote endpoint) needs a policy of your own.

**Network policies.** Kubemoot's generated policies (default-deny ingress per crew namespace) are on in both modes. They need a CNI that enforces `NetworkPolicy`; kind's default CNI (kindnet) enforces them, and a CNI that does not enforces nothing and costs nothing. The door still admits the API server's service proxy (`kubectl kmoot ask`): the chart finds the API server's addresses in the `kubernetes` EndpointSlice at install time and admits them as single-address ranges (`security.networkPolicies.apiServerAddresses` gives them by hand when the render has no cluster access, as with `helm template` or Argo CD). A Gateway API proxy outside Cilium needs its namespace in `security.networkPolicies.trustedIngressNamespaces`. See [Network policies](../../concepts/network-policies/).

## Moving between modes

Switching a running install from `demo` to `production` with `helm upgrade --set global.mode=production` removes the bindings, the anonymous door setting and the dashboard's anonymous role, and adds the policies. Conversations, crews and data are untouched. Switch back and the demo defaults return. A setting you gave an explicit value stays as you set it throughout.

## Where the profile ends

The mode does not change transport (internal TLS on the gateways stays on, the discussion gateway keeps its plain listener) or the bus credential lifetime. Those are separate settings with their own pages: [Encrypted internal calls](../encrypted-internal-calls/), [Connecting to NATS](../nats-connection/).
