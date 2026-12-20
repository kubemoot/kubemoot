# Security Policy

Report vulnerabilities privately to security@kubemoot.org. Do not open a public issue,
Discussion, or pull request for a security report.

The full policy, including supported versions and coordinated disclosure, is on the
[Security page of kubemoot.org](https://kubemoot.org/docs/community/security/). This file
holds the platform's security model and known limitations.

## Security model and known limitations

Kubemoot is a `v1alpha1` platform to evaluate and shape. Read this section before you
install it anywhere that holds data or credentials you care about.

### In-cluster endpoints are unauthenticated

Most in-cluster endpoints accept requests without authentication: the NATS message bus,
the dashboard, the MCP bridge in front of every MCP server,
an agent's chat endpoint, the discussion gateway, and the operator's report server. The
crew liaison accepts an optional bearer token; with no token set it is open to the
cluster. No NetworkPolicy ships for these endpoints, so the effective boundary is
"any pod in the cluster". Put an authenticating proxy in front of the dashboard and the
discussion gateway, and restrict who can run pods in namespaces that host Kubemoot.
Whether the dashboard chart publishes a Gateway route is a chart value
(`gateway.enabled`); the application has no authentication either way.

The MCP gateway's registration API is the exception. It runs on its own port, requires a
bearer token the operator generates per MCPGateway, and a NetworkPolicy the operator
creates admits only the operator to that port. Agents keep the tool port and the
read-only tool list.

### The bus is divided per namespace

Every namespace that holds a crew or a Moot has a NATS account of its own, signed by the
operator, and every component that dials NATS is a user in it with a short-lived credential
limited to its own crew's streams and buckets. Another namespace cannot read a subject, a
bucket or an owner record, and only the Moot's door (or a crew's own door) can publish a
request. Break-glass access to one namespace is a `BusAccess`: short-lived, read only unless
asked otherwise, revoked when it ends, and logged. The server must run in operator mode; see
[The bus: one NATS account per namespace](https://github.com/kubemoot/kubemoot/blob/main/docs/operating/bus-accounts.md)
and [Connecting to NATS with TLS and credentials](https://github.com/kubemoot/kubemoot/blob/main/docs/operating/nats-connection.md).
Inside a namespace the crews are one trust domain for reading: they share the account. TLS is
off by default and a NetworkPolicy that limits ingress to NATS is a direction, not a shipped feature.
What NATS keeps, for how long, and how to encrypt it
is in
[Data ownership](https://github.com/kubemoot/kubemoot/blob/main/docs/operating/data-ownership.md).

### Creating Kubemoot resources is equivalent to creating pods

An `Agent`, `MCPServer`, or `RAGSource` selects a container image and a service account
(`spec.deployment.image` and `spec.deployment.serviceAccountName` on an `Agent`;
`spec.image` and `spec.serviceAccountName` on an `MCPServer`; `spec.indexer.image` and
`spec.indexer.serviceAccountName` on a `RAGSource`).
Anyone who can create these resources can run arbitrary images with those service
accounts. Grant create access to them as you would grant it for `Pod`.

### Internal MCP servers and cluster credentials

The operator chart can deploy internal MCP servers (`internalAgents.enabled`). When
enabled, they run behind the `kubemoot-mcpserver-creator` `ClusterRole`, which creates and
updates Kubemoot `mcpservers`, `ragsources`, and `agents` cluster-wide and
reads pods, namespaces, services, ConfigMaps, workloads, and jobs. Inspect the rendered role
(`kubectl get clusterrole kubemoot-mcpserver-creator -o yaml`) and remove any rule that
grants `secrets` before you rely on it. Check the chart's `values.yaml` for the current
default of `internalAgents.enabled`; the quickstart disables it. Leave it disabled unless
you use the internal MCP servers, and bind any Kubernetes-facing MCP server to a narrow
`Role` in the crew's namespace.

The chart's `verify` value, when enabled, creates the `kubemoot-verify-runner` service
account with a `ClusterRole` that has full access to Kubemoot resources and create and
delete on Jobs, and may create, read and delete a `BusAccess`, which the smoke test uses to get a
short-lived bus credential for the one crew's namespace it asks. It reads Secrets only in the release namespace, through a `Role`, not
cluster-wide. Leave it disabled unless you run the verify jobs.

The reference crews in the `crews` repository bind tools with cluster-wide read access,
including Secrets, plus pod exec and workload patch and scale, for demonstration. Review
each chart's RBAC before installing it, and give a crew read-only credentials wherever it
does not need to change anything.

### Agents follow text they read

An agent acts on text from its tools, documents, and the web. A prompt injected through
any of them can steer a tool-calling agent. Limit each agent to the tools its role needs
(`spec.enabledTools`) and to read-only credentials. The
[Crew threat model](https://kubemoot.org/docs/concepts/crew-threat-model/) follows an
injected instruction through a crew and lists what is and is not defended.

### The code sandbox relies on NetworkPolicy enforcement

Kubemoot ships no NetworkPolicy for the code sandbox. A crew chart that deploys the sandbox
can add one that limits it to NATS and DNS; a cluster CNI that does not enforce
NetworkPolicy (plain flannel, for example) ignores it, and the sandbox then has
unrestricted network access. Inside the pod there is no process-count limit and the
program runs as the sandbox server's user (uid 1000). The operator applies a
`RuntimeDefault` seccomp profile and drops all capabilities; CPU and memory limits are
whatever the `MCPServer` declares. Use a CNI that enforces NetworkPolicy and add a policy
before enabling the sandbox.

### API stability and platforms

- The API group `kubemoot.ai/v1alpha1` can change between releases.
- Release images are `amd64` only today. See the
  [Roadmap](https://kubemoot.org/docs/introduction/roadmap/).
- Base and third-party images are referenced by tag, some of them `latest`; not all are pinned by digest.
