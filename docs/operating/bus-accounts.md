---
title: "The bus: one NATS account per namespace"
description: "How Kubemoot separates namespaces and crews on NATS: an account for each namespace, a user for each component, the rules every message receiver applies, break-glass access, storage caps and credential rotation."
weight: 5
---

Every namespace that holds a crew or a Moot has a NATS account of its own. An account is a separate subject space and a separate JetStream, so one namespace cannot read, list, watch or write another's streams, buckets or messages, whatever name they carry. Two crews called `alpha` in two namespaces share nothing.

The Kubemoot operator signs the accounts and the credentials. The NATS server trusts the operator's key and never calls Kubemoot, so a Kubemoot outage leaves every issued credential working until it expires. The operator in "operator mode" is the NATS server's own JWT trust model, a signing key the server trusts; it is not the retired NATS Operator for Kubernetes (`NatsCluster`), which Kubemoot does not use. Isolation is on for every install; there is no mode that turns it off.

## The accounts

| Account | Who uses it | What it holds |
|---------|-------------|---------------|
| One per namespace | The crews of the namespace, the operator's connection to it, the dashboard's live feed (read only) | Each crew's streams, buckets and object stores, and the namespace's chat stream |
| `KUBEMOOT` | The placement service, the accelerator MCP server, the crew liaison, the dashboard observer, the operator | The assets that belong to no namespace: server state, tickets, demand, performance, model quality and calibration, the placement leader lease, the liaison's tokens, and the operator, chronicle and quality streams |
| `SYS` | The operator, to push and drop accounts and to watch connections | Nothing. It administers the server and holds no data |

A crew reaches placement and model data through the placement service over HTTP and never through the bus. The one thing that crosses an account is a request to wake or release a model: the `KUBEMOOT` account offers it as a service, every namespace account imports it, and the answer returns to the asker.

The `KUBEMOOT` account exists from the start: the operator makes it, its assets and the credential of each cluster component as soon as the trust Secret exists, before any crew or Moot, so a fresh install has the dashboard and the placement service running with no crew. It is renewed with the other credentials and is never dropped with a namespace.

## What a crew owns

Inside its namespace's account every crew has streams and buckets of its own, named `<kind>_<crew>`:

| Kind | Name |
|------|------|
| Streams | `KUBEMOOT_DISCUSS_<crew>`, `KUBEMOOT_COORDINATOR_<crew>`, `KUBEMOOT_REQUEST_<crew>`, `KUBEMOOT_RECRUIT_<crew>` |
| KV buckets | `kubemoot_agent_state_<crew>` (the heartbeats), `kubemoot_conversations_<crew>`, `kubemoot_coordinator_leases_<crew>`, `kubemoot_latency_<crew>`, `kubemoot_crew_resumes_<crew>`, `kubemoot_scheduled_<crew>` |
| Object stores | `kubemoot_workspace_<crew>`, `kubemoot_fitness_artifacts_<crew>` |

The namespace's chat stream `KUBEMOOT_CHAT` is the one asset that is not a crew's: chat subjects name an agent, not a crew, and no agent holds a consumer on it.

A permission can name a stream or bucket in the JetStream API subject, but it cannot narrow what a request carries in its body. A list of a shared bucket asks for every key, and no permission can cut that down. So a bucket is never shared between crews: a crew name is a DNS label with no underscore, so `<kind>_<crew>` cannot be another crew's name, and `alpha` never covers `alpha-b`.

A crew's memory is not among them: it lives in the [Moot store](../../reference/moot-store/), which the agent calls over its own authenticated API. Releases before 0.98 kept it in a `kubemoot_crew_memory_<crew>` bucket; that bucket and its grants are gone (a clean cut, not migrated).

The recruit stream holds a crew's requests for help until the operator takes them (a work queue of at most 64 messages, 1 MiB). Only the Moot's door may publish to `kubemoot.recruit.<namespace>.<crew>.q`, on behalf of the `request_help` tool of the crew liaison, and only the operator reads it, through the durable consumer `recruit-<namespace>-<crew>`.

**The operator creates every stream, bucket, object store and durable consumer. No agent-side user can create one.** A component that finds its asset missing waits and retries.

## The users

Each component connects as a user of its own, with exactly the permissions of its job, and a reply prefix of its own so it cannot read another component's answers:

| User | Reaches |
|------|---------|
| agent (the runtime) | Its crew's discussion, conversations, latency and workspace, its own heartbeat key, its own durable consumer, its own chat events and the model wake request; for a coordinator also the request queue, the decision log, the thread leases and the crew's lifecycle signals (the ready and waking signals the specialists publish, which it subscribes to) |
| sidecar | Its crew's discussion, its own signals and heartbeat, the consumer made for it, the workspace |
| door (a Moot's door) | One user for the whole namespace, minted when the namespace has a Moot: it holds the gateway profile below for each crew of the namespace, and the namespace's one bucket of conversation owner records (`kubemoot_conversation_owners`), which no agent can reach. The credential is re-minted when a crew comes or goes |
| store (a Moot's durable store) | One user per Moot, with its Secret `nats.s.<namespace>` in the operator's namespace (the operator copies it into the Moot's namespace, where the store runs): it reads and writes the store's buckets and streams, `mootstore_*`, which the operator made for the namespace and each crew. It creates nothing and holds no grant on a crew's assets. Re-minted when the crew list changes, and a crew that is gone loses its store assets. The old user is revoked at once, so the pod reconnects with the new credential once the mounted Secret syncs (up to about a minute) |
| door (a Moot's one gateway, `nats.d.door`) | Holds, for each of the namespace's crews, the only grant that may publish that crew's request subject, which closes a forged thread start; it reads the discussion and the decision log, owns the conversations and writes the namespace's owner records, reads state and the workspace. Re-minted when the crew list changes |
| materializer and workspace MCP | The crew's workspace, read only, and the notices of new artifacts |
| scheduling MCP | The crew's scheduled wake-ups |
| fitness runner | The crew's workspace (read) and its fitness artifacts |
| indexer | The one bucket a RAGSource names, read only |
| operator | Everything inside one account, through a connection per account |

No profile holds `$JS.API.>`, a stream or consumer listing, the creation, update, deletion or purge of a stream (the gateway purges only its own crew's discussion and decision-log streams, to erase a deleted conversation), `_INBOX.>`, `$SYS`, or a bare wildcard. Every profile names both its publish and its subscribe list, because an empty list in a NATS user means everything. The coordinator's request consumer, `request-<namespace>-<crew>`, is made by the operator like every other durable consumer: the coordinator fetches from it by name and acknowledges.

The agent's profile is held to what the runtime uses, in both directions. A fixture (`operator/pkg/mesh/testdata/agent-nats-usage.json`) lists every subject, bucket, object store and stream the runtime uses, by role (specialist and coordinator). The operator's test requires the agent user to hold exactly that, and a test in the runtime scans its code for the subject families, buckets, streams and classes that call NATS and requires the fixture to list exactly those. A change to what the runtime uses fails a test until the fixture and the grants change with it. One asset the runtime uses is listed as known and ungranted: the scheduler's per-agent performance history (`kubemoot_scheduler_performance`) is a cluster bucket whose key joins namespace and agent, so a grant cannot be limited to a crew's own keys. An agent runs without that history, with a warning, until its design settles.

A component that wants more than its profile does not get it by a wider grant: collaboration between crews of a namespace widens permissions by policy, one profile at a time.

### An MCP server's access

An MCP server that dials NATS names a built-in profile in an annotation:

```yaml
annotations:
  kubemoot.ai/nats-connection: workspace-read   # or scheduled, materializer; "true" means workspace-read
  kubemoot.ai/nats-crew: homelab-pilot          # the crew whose assets the profile is granted on
  kubemoot.ai/nats-containers: materializer     # optional; the main container only when absent
```

A workspace server needs no annotation: an MCPServer with `spec.kubemootImage: workspaceAccess` and `spec.egress.bus: true` takes the `workspace-read` profile, on the crew named by its `kubemoot.ai/crew` label, else on the only Crew of its namespace. A namespace with several Crews and no label gives the server no credential, so name the crew in the label or the annotation. A Crew created after the server is picked up when it appears.

The operator mints one user for the server and mounts its credential only into the containers named. A code sandbox's main container, which shares the pod's network, holds none.

## Two rules against a forged delivery

NATS checks the permission to create a consumer but not where the consumer delivers: the delivery subject travels in the body of the request. An agent that may create a consumer on its own stream can therefore aim its messages at a subject another crew listens on. Permissions cannot stop that, so there are two rules.

**Every stream has wildcard subjects.** The server stores in a stream a message a consumer delivers to one of the stream's literal subjects, but not one delivered to a subject the stream captures with a wildcard. A crew's streams capture `kubemoot.discuss.<ns>.<crew>.>`, `kubemoot.coordinator.<ns>.<crew>.>` and `kubemoot.request.<ns>.<crew>.>` (requests are published to `kubemoot.request.<ns>.<crew>.q`), and a bucket or object store captures `$KV.<bucket>.>` or `$O.<bucket>.C.>` and `.M.>`. The isolation tests pin this: no stream of a crew has a literal subject, and a consumer aimed at another crew's discussion stream, at the request stream and at a peer's bucket stores nothing there.

**Every receiver checks where a message came from:**

- A **push subscription** on a crew's stream drops a message whose acknowledgement reply names another stream. The reply carries the stream by position (`$JS.ACK.<stream>.<consumer>...`), never searched for, because a consumer's name is chosen by whoever creates it.
- A **plain subscription** drops any message that carries a `$JS.ACK.` reply. A plain subscription never legitimately receives one.

The Java agent runtime, the Go sidecar, the gateway, the materializer, the operator and the dashboard all apply the rule, and a test in the isolation suite runs the forgery and expects the drop.

## Credentials

A component's credential is a `.creds` file in a Secret the operator makes, named `nats.a.<crew>.<agent>.<component>` for an agent, `nats.c.<crew>.<component>` for a crew-level component, `nats.m.<server>` for an MCP server, `nats.i.<ragsource>` for an indexing Job and `nats.k.<component>` for a cluster-wide one (in the operator's namespace). The class letter and the dots make the name say which component it is for: a crew called `a-b` with an agent `c` and a crew `a` with an agent `b-c` never share a Secret. It is mounted at `bus.credentialsDir` or named by `NATS_CREDS_FILE`, with `NATS_INBOX_PREFIX` naming the reply prefix.

Every credential expires. A component's lives 30 days. The operator mints a new one into the same Secret when two thirds of its life have passed (on the next reconcile, which runs at least every six hours), the kubelet refreshes the mounted file, and a client reads it at its next connect. The operator's own connections mint a fresh one-hour certificate at every connect.

To revoke a credential before its expiry, the operator adds the user to the account's revocation list and pushes the account; the server then refuses it.

### The trust and its rotation

The trust is two keys: the operator key and the system account key. They live in the Secret `kubemoot-nats-trust` in the operator's namespace, made once by `bus-init` before the NATS server starts. Each account has its own key in a Secret `kubemoot-nats-acct-<namespace>` in the same namespace.

`bus-init` prints the Secret and the values the NATS chart needs (the operator certificate, the system account's id and certificate, the resolver). The quickstart does this for you. For a GitOps install, run it once, commit the public values and create the Secret like any other:

```bash
kubectl run bus-init -n kubemoot --rm -i --restart=Never --image=<operator image> \
  -- bus-init --namespace kubemoot
```

To print the values again for an install that exists, give it the seeds from the Secret (`--operator-seed-file`, `--system-seed-file`).

To rotate the operator key once a year: run `bus-init` for a new trust, update the Secret and the NATS values together, and let the server reload its configuration; the operator re-signs every account with the new key on its next reconcile, and every credential is re-minted when it next rotates. Until the server trusts the new key, no account is accepted, so do both changes in one deployment.

## Storage

An account's JetStream limit is its storage cap. The server counts what each stream and bucket may grow to against the cap, used or not, so every stream and bucket has a size and the sum of a crew's is its reservation: about 540 MiB with the default sizes (`nats.streams` and `nats.stores` set the larger ones). A cap of 4 GiB, the default, holds seven crews. A Moot sets its own cap:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata: {name: team}
spec:
  bus:
    storageCap: 8Gi
```

The caps of every account together must fit in the NATS server's file store (the volume): when they do not, the server does not enable JetStream for the account that does not fit, and its calls get no answer. The Moot's `Bus` condition then says so and names the cap to lower or the volume to grow. Once there is room, for example after another Moot is deleted, the operator asks the server again and the account gets its storage within a minute; until then the Moot and its crews can still be deleted. `status.bus` shows the account's id, its cap and what its crews reserve.

A crew that is deleted first has its facts moved to the Moot, then its streams and buckets removed. A namespace with no crew and no Moot loses its account, with everything in it. Deleting a Moot deletes every stream, KV bucket and object store of its account first (so no JetStream file stays on the server's disk) and then the account, in its finalizer; the Moot is not released until both are done.

## Break-glass access

No standing credential reads every namespace. A person troubleshooting one namespace asks for a short-lived one by creating a `BusAccess`, which is cluster scoped and which nobody may create until a ClusterRole is bound to them (the chart ships `<release>-bus-breakglass`):

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: BusAccess
metadata: {name: team-stuck-thread}
spec:
  namespace: team
  reason: a thread stopped answering after the rollout
  duration: 15m      # the default; an hour at most
  write: false       # read and list only; true publishes anywhere in the account
```

The operator issues a user in that namespace's account and puts the credential in a Secret `busaccess-<name>` in its own namespace (`status.secretName`). That namespace also holds the trust and the account keys, so the right to read one Secret there is given by name to the people who may troubleshoot, as a Role of your own; the chart grants none. A read-only credential lists and reads every stream and bucket by info, listing and message get; it creates no consumer, publishes to no data subject and changes nothing. When the duration ends, or the `BusAccess` is deleted, the operator revokes the user in the account, so even a copy of the credential stops working, and removes the Secret.

Every issue and every end is an Event on the `BusAccess`, a line in the operator's log with the reason, and the user's name in the server's own connection events (`breakglass/<name>`), which the operator logs again each time the credential connects.

## Limits to know

- An account's certificate lists the live feed of every namespace it is shown, so the `KUBEMOOT` account's certificate grows with the number of namespaces, and the server limits how large an account certificate may be.
- The read-only break-glass credential cannot read an object store's chunks, because that needs a consumer; use a write credential for that.
- An Agent outside a Crew has no crew's streams and gets no credential.
- Crews do not talk to each other on the bus. A call from one crew to another goes through the Moot's door as an HTTP call carrying the calling crew's ServiceAccount token, and the door alone publishes to the callee's request subject. No profile holds a subject for peers, and the lineage records the door writes live in the namespace's existing conversation owner bucket. See [Crews as Peers](../../concepts/crews-as-peers/).

## A reissued credential reaches the clients that are already connected

A NATS connection keeps the permissions it was admitted with, so a credential the operator reissues with new grants changes nothing for a client that is already connected. The kubelet updates the mounted Secret file in place, so every client watches the directory of its credential file, and when the file's content differs from what the connection was made with it reconnects, which reads the new credential. Java clients (the placement service and the agent runtime) do it through `NatsConnectionSettings`, Go components through `natsconn.Connect`, one watch per connection that ends when the connection closes, and both behave the same: the file is hashed before each read and again on each directory event, a different hash forces a reconnect, and a rewrite with the same content does nothing. Nothing waits on a timer.
