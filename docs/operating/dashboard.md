---
title: "Kubemoot Dashboard"
description: "The Kubemoot Dashboard is a web UI that lists resources across namespaces, shows accelerator and model state, streams live agent discussions and NATS messages, and lets a signed-in person ask a crew and manage their own conversations."
weight: 2
---

## Overview

The Kubemoot Dashboard is a web UI for looking at a running Kubemoot installation. It reads, and the few changes it makes (asking a crew, and acting on a conversation) it makes as you. It lists Kubemoot resources across namespaces, shows accelerator node and model state, and streams agent discussions and NATS messages as they happen. It is a SvelteKit application that reads the Kubernetes API and the NATS bus from the server side; the browser never connects to either directly.

You sign in with a Kubernetes bearer token, the way you do in Headlamp, and the dashboard then acts as you: every Kubernetes call it makes for you uses your token, so your own RBAC decides what you see, and you can ask a crew a question as the same Kubernetes user `kubectl kmoot` acts as. See [Signing in](#signing-in).

The dashboard acts as you in two ways. Through the crew's discussion gateway you can ask a question, follow up, stop, pause or resume a conversation, and delete one, each with your own token, so the gateway's access rules and conversation ownership apply. Through the Kubernetes API, with the same token, you can delete a crew or a fitness run: the dashboard deletes the resource and the operator's finalizer removes what it owned. It can import an OMPI export into a crew's or the Moot's memory as you (the operator checks that you may update the crew or the Moot), but it cannot edit a single fact or load or unload a model; those changes are made with `kubectl kmoot` or CrewForge (`kubectl` only where `kubectl kmoot` has no command); the dashboard shows no command boxes or terminal tips. See [Where changes are made](#where-changes-are-made).

Metrics, logs, and traces are not part of the dashboard. For those, see [Observability](../observability/).

## Install

The dashboard is an optional part of the `kubemoot-operator` chart, off by default. It needs a sign-in, but the NATS views still read with the dashboard's own connection (see [What runs as you](#what-runs-as-you)), so enable it on a cluster you control and read [SECURITY.md](https://github.com/kubemoot/kubemoot/blob/main/SECURITY.md). Turn it on with one flag when you install the operator:

```bash
helm upgrade --install kubemoot-operator \
  oci://ghcr.io/kubemoot/charts/kubemoot-operator \
  --namespace kubemoot --create-namespace \
  --set dashboard.enabled=true
```

Every dashboard setting lives under `dashboard:` in the operator chart's values, with the defaults of the standalone chart. `global.imageRegistry` and `global.imagePullSecrets` apply to the dashboard image as they do to the operator's. The chart exposes the app under the `/dashboard` path prefix and creates no route. To look at it, port-forward the service (named after the release, `kubemoot-operator-dashboard` for the release above):

```bash
kubectl -n kubemoot port-forward svc/kubemoot-operator-dashboard 8080:80
```

Then open `http://localhost:8080/dashboard`.

### Standalone chart

The dashboard chart is also published on its own, for a cluster where the operator is installed another way:

```bash
helm upgrade --install kubemoot-dashboard \
  oci://ghcr.io/kubemoot/charts/kubemoot-dashboard \
  --namespace kubemoot --create-namespace
```

Its service is `kubemoot-dashboard`, so the port-forward target is `svc/kubemoot-dashboard`. Do not run both the standalone release and `dashboard.enabled=true` in one namespace unless you want two dashboards.

### Publishing on a hostname

To publish it on a hostname, the chart renders a Gateway API `HTTPRoute` when `gateway.enabled` is true (`dashboard.gateway.enabled` in the operator chart; see the chart's `values.yaml` for the default) or an `Ingress` when `ingress.enabled` is true:

```yaml
gateway:                      # nest under dashboard: in the operator chart's values
  enabled: true
  name: gateway
  namespace: default
  hostnames:
    - kubemoot.example.com
  pathPrefix: /dashboard
```

The dashboard asks every visitor to sign in with a token, whether or not the chart publishes the route. Serve it over HTTPS: the session cookie is `Secure`, and a token pasted over plain HTTP crosses the network readable. When a proxy ends TLS in front of the dashboard, make sure the dashboard sees the public origin (adapter-node's `ORIGIN` environment variable, or its protocol and host header variables), because every request that changes something must carry an `Origin` that matches it. People who have no Kubernetes token can sign in through your identity provider; see [Signing in with your identity provider](#signing-in-with-your-identity-provider).

## Signing in

Every page shows the sign-in page until you sign in. Paste a Kubernetes bearer token and press **Sign in**. The dashboard checks it with the API server (a TokenReview) and refuses one that the cluster does not accept or that has expired. The sign-in page leads with the way that works with any `kubectl`, for a ServiceAccount you may create tokens for, and gives the `kubectl kmoot` way second:

```bash
kubectl create token <serviceaccount> -n <namespace> --duration=12h
kubectl kmoot dashboard token                   # for the user the current context acts as
```

`kubectl kmoot dashboard token` needs a `kubectl kmoot` release that has the command.

Once you are signed in the top bar shows **Signed in as** your Kubernetes user name, and **Sign out** forgets the token.

How the token is kept:

- It lives only in the dashboard server's memory, in a session keyed by a random id. The browser holds just that id, in a cookie that is `HttpOnly` (page scripts cannot read it), `Secure`, `SameSite=Strict` and limited to the dashboard's path. The token is never written to disk, a log or a trace, and never reaches the browser's scripts.
- The session ends at the token's own expiry when the token is a JWT with one, and in any case after `auth.sessionMaxMinutes` (8 hours by default). Signing out ends it at once.
- A restart of the dashboard pod signs everyone out. With more than one replica, use session affinity so a person's requests reach the pod that holds their session.
- Every request that changes something (sign-in, sign-out, asking a crew) must come from the dashboard's own origin; a request from another site is refused. The dashboard checks it in one place, the server hook, for every method and content type (SvelteKit's own form-only check is turned off so there is one). The origin it expects is, in this order: `auth.origin` when set; otherwise the scheme the client used with the host it asked for. The scheme is the one a trusted proxy forwards in `X-Forwarded-Proto` when `auth.trustForwardedHeaders` is on, else the connection's own, so a plain-HTTP `kubectl port-forward` to `http://localhost:8080` works with the default empty `auth.origin`. An `Origin` that does not match is refused (403) and the answer says which origin it expected. Behind a proxy that ends TLS, set `auth.origin` to the public origin, or turn on `auth.trustForwardedHeaders` when the proxy sets `X-Forwarded-Proto` and `X-Forwarded-Host` and no client can reach the dashboard around it. A dashboard that people reach by a name (not only by a port-forward) should set `auth.origin`, so the expected origin does not depend on the `Host` header the client sends.
- Open streams (live lists, discussion streams, the answer to a question) end when the session does, whether by sign-out or expiry.
- Signing in again replaces the browser's earlier session. One user may hold 20 sessions at once, and sign-in attempts are limited (10 a minute per client address, 120 a minute in all) because each one costs the API server a TokenReview.
- The cookie is `Secure` except on a plain-http `localhost` port-forward, which Safari would otherwise refuse.

### What a person needs

The dashboard shows only what your own Kubernetes permissions allow, so a person who signs in needs these:

- **Kubemoot resources.** The operator chart ships the ClusterRole `kubemoot-viewer`: `get`, `list` and `watch` on every Kubemoot kind, and nothing else. It carries the standard aggregation labels (`rbac.authorization.k8s.io/aggregate-to-view`, `-edit` and `-admin`), so anyone who can `view` a namespace reads Kubemoot resources in it, and a ClusterRoleBinding to the built-in `view` role reads them in every namespace. It does not grant the `crews/conversations` right (see [Acting on a conversation](#acting-on-a-conversation)); that stays a separate, deliberate grant.
- **The shared catalog.** The Models, Model servers, Embedding models and MCP catalogs live in the operator's namespace, where `view` in a crew namespace grants nothing. The operator chart ships a Role `<release>-catalog-reader` there (`get`, `list` and `watch` on those four kinds, nothing else) and binds it to the group `system:authenticated`, so every signed-in person may read the shared catalog and the Models page shows what their crew runs on. None of it is person data. Set `catalog.readableByAuthenticated: false` to hide it; those four pages then say that the shared catalog is not readable with your access. The dashboard asks the API server with your own token whether you may `list` each of the four kinds in the operator's namespace, one review per kind.
- **Nodes.** The Nodes page, a node's page and the accelerator panels read cluster nodes, which the built-in `view` role does not include. Grant `get`, `list` and `watch` on `nodes` (a ClusterRole and ClusterRoleBinding of your own) to the people who should see them; without it the page says you do not have permission. Two more reads add use to those pages: `get` and `list` on `nodes` in the `metrics.k8s.io` group (CPU and memory use, served by metrics-server) and `list` on `pods` (pods per node, and the pods on a node's page). Without one of them the page still lists the nodes and says which reading is missing; it never shows a zero in its place.
- **The Moot and crew selectors.** The top bar lists the Moot of each namespace you may read, then the crews of the chosen Moot. A namespace is offered when your own token may `get` Crews in it; each namespace is then listed on its own with your token, so a person with `get` and `list` on `crews` in one namespace only sees that namespace and its crews, never an empty selector. Which selectors a page has, and where they offer "All", is set by the page's scope; see [Filters](#filters).
- **The live feed.** `get` on `crews` in each namespace you want to see. No cluster-wide right is needed (see [What runs as you](#what-runs-as-you)).
- **Asking a crew.** `get` on the Crew, and whatever the crew's gateway requires of you.

A token for a ServiceAccount works the same way: bind the ServiceAccount to `view`, and add the node role for the Nodes page.

### What runs as you

Every Kubernetes API call the dashboard server makes while you are signed in uses your token, not the dashboard's ServiceAccount: lists, gets and watches of Kubemoot resources, nodes, namespaces and ConfigMaps, the Moots, the operator's version panel, and the calls to the operator's [report service](#the-operator-report-service), which checks your token with a TokenReview and a SubjectAccessReview. A call your RBAC refuses shows "You do not have permission to see this" in the view, not an error page.

Two kinds of data reach the dashboard, and neither is read from the bus with a right of the dashboard's own:

- **The live feed.** The dashboard's NATS user is the cluster account's `observer`. It reads only the live feed that each namespace exports (`from.>`, what is published while the page is open) and holds no stored data: no stream, key-value bucket or object store. The feed is the namespace's, so it cannot be tied to you. So that your RBAC still decides, a namespace's feed is shown only when your own token may `get` Crews there (a SelfSubjectAccessReview per namespace, rechecked every ten seconds). The check is per namespace, not per conversation: whoever may `get` Crews in a namespace sees what its crews do live, owner or not.
- **Stored data** (conversation history and each conversation's turns, crew memory, workspace files, fitness artifacts). These come through the namespace's [Moot](../../reference/moot/) door as you, with your own token, the same way `kubectl kmoot` reads them. The door checks your token and your right to use the crew, and answers only for what is yours: your own conversations, not another person's. A conversation that began before the page opened, and its first question, are listed and read there, never from the bus.

A few things do not run as you:

| What | Why |
|------|-----|
| The live feed | The observer is the dashboard's own NATS connection, which the bus cannot tie to you. Your rights decide which namespaces' feeds are shown (above) |
| The candidate namespaces | The ServiceAccount lists Crews cluster-wide, to name the namespaces to check with your token, and nothing else (it lists namespaces, not data) |
| The sign-in check itself | The dashboard's ServiceAccount creates the TokenReview, which is why it holds that right |
| The health probe (`/api/health`) | It carries no data and must answer without a session |
| The namespace scope of a [workshop instance](#a-workshop-instance) | It is the instance's own setting, resolved with that instance's ServiceAccount |

**Which namespaces are checked.** The ServiceAccount lists Crews across the cluster to find the namespaces that hold crews (`rbac.crewNamespaceDiscovery`, which follows the [install mode](../hardened-production-profile/): on in `demo`, off in `production`; `dashboard.rbac.crewNamespaceDiscovery` in the operator chart), limits them to the namespaces the instance serves, and keeps each one your own token may `get` Crews in. Every list you see is then made namespace by namespace with your token: the Moots, the crews, the conversations. A person with `get` on `crews` in one namespace sees that namespace and no other, with no cluster-wide right. A review that cannot be made counts as no, so the views show nothing rather than everything. With the value turned off the ServiceAccount holds only the TokenReview right and a signed-in person sees no namespace.


### Asking a crew

On the Conversations page a signed-in person starts a conversation with the compact **+** button beside the page title (its tooltip says "Start a new conversation with the crew"). When the page opens with no conversation named in its address, the newest conversation of the list opens and its card is highlighted, as the newest thread does on Discussions. The **+** button clears that choice and shows the empty composer: the right pane shows one large question box in the middle under "Ask the `<crew>` crew" (the crew chosen in the top bar) and the line "Your question starts a new conversation."; asking there needs no other step. Once a conversation is open or the first question is sent, the box sits at the bottom of the pane as a compact reply field (Enter sends, Shift+Enter starts a new line). A visitor who is not signed in sees "Sign in to ask the crew." in its place. The question goes through the namespace's door with your token (`Authorization: Bearer`), exactly as `kubectl kmoot conversation ask` sends it, so the door's access rules and conversation ownership apply and the conversation belongs to you. The dashboard also needs `get` on the Crew with your token before it sends anything. The door's refusals appear next to the field with their status: 401 (the crew did not accept your token), 403 (no permission to use the crew), 404 (the conversation is not yours). The answer streams back through the door as you. The question is listed first at once and opens, and its id goes into the page address (`?conversation=<id>`), without waiting for the bus. The list has one entry per conversation (a follow-up joins its conversation), newest activity first. Its entries and their first questions come from the door's list for the chosen crew, as `kubectl kmoot conversation list` shows them, so a conversation that began before the page opened is named by its question, never "Question not loaded yet". Opening one reads its turns through the door. **Mine** limits the list to the conversations the door lists for you. An empty list says why: **No conversations yet.**, **No conversations in this time range.** (a filter), or the door's refusal in its words.

The dashboard reaches a namespace's gateway at the Service the namespace's [Moot](../../reference/moot/) reports in `status.doorAddress`: the Moot's one door, which serves every crew in the namespace and is told the crew in each call. It always reaches that Service inside the namespace over https, whatever the address is: an address that names another host or namespace, or an address of a shared Gateway's route, reaches the namespace's `moot-door` Service instead, so a token never goes elsewhere. Moots are cluster scoped and people hold no cluster-wide grant on them, so the dashboard lists them, with your own token like every other read, through the operator's [reports API](../../reference/moot/#listing-moots-as-a-person), which returns only the Moots whose namespace you may `get crews` in, and finds the namespace's Moot there by its `status.namespace`. A person who asks a crew in a namespace whose Moot that list does not show is told so, in words, and nothing is asked. Every namespace with a crew has a Moot: the operator makes the default one when none is declared. A crew's page shows which Moot serves it. The certificate the operator signs from the install CA ([encrypted calls that carry credentials](../encrypted-internal-calls/)). The chart mounts the CA bundle the operator publishes (`installCA.configMap`) and the dashboard refuses a gateway whose certificate that CA did not sign. With `discussionGateway.tls.enabled: false` set `auth.doorUrl` to an `http` door URL, with `{namespace}` where the namespace goes, such as `http://moot-door.{namespace}.svc.cluster.local` (a trusted network only: your token crosses the pod network unencrypted); its scheme then keeps a Moot's door as the Moot published it, over http. If you use network policies, allow the dashboard's namespace in the Moot's `spec.door.network.allowedIngress`.

### Filtering and searching conversations

The Conversations list and the Discussions list share one bar above them: a search field with an **(i)** that opens its syntax, a status menu (active, closed, failed), **Mine** (once you are signed in; its tooltip says "Only conversations you started") and a time range menu; the Moot and crew are the top-bar selectors. The search field is always visible. The status menu, **Mine**, the time range menu and, on Conversations for a person who may use it, **Everyone's conversations** sit under a **Filters** toggle that is collapsed by default; the toggle shows how many of them are set, such as **Filters (2)** (the search is not counted), so a collapsed bar never hides why the list is short. Each filter set shows as a chip you remove with one click, and all of them live in the page address (`?status=failed&mine=1&range=custom&from=2026-11-01T09:00&to=2026-11-21T17:30&q=gpu`), so a link reproduces the view.

The time range menu offers Anytime, Last 10 minutes, Last hour, Last 6 hours, Today, Last 24 hours, Last 3 days, This week (from Monday), This month, Last 3 months and Custom. **Custom** opens a small popover with **From** and **To** date-and-time inputs; either end may be left empty. Both pages open on **Last 24 hours**: a conversation list is for what is happening now, and an older conversation is one menu choice away (its chip removes the range). The address carries `range=` only when it is not the default, and `range=any` for Anytime.

The status, **Mine**, time range and search stick for you: they are kept in this browser (localStorage) per page, and a link that sets no filter opens on the ones you last chose. When the browser blocks storage, the lists open on the default filter and nothing is remembered. **Mine** uses the conversations the door lists for you for the chosen crew; a crew you may not use lists none, and the list says why.

The search takes a small syntax, the same on both pages. Words separated by spaces must all match, without regard to case, in the question and the messages of a conversation: `namespace` finds conversations containing "namespace". A leading `-` excludes: `namespace -smoke` keeps those matching "namespace" and drops any whose question or messages contain "smoke". A quoted phrase matches as a phrase, and `-"..."` excludes it. An empty query, or one of only exclusions such as `-smoke`, works too; a stray `-` is ignored.

Search runs in the browser over the discussions the live feed has delivered while the page is open and highlights the matching text in the Conversations list. It does not reach anything the page has not received; the bar says how many discussions it is searching. Earlier conversations are read through the door, in the Conversations list. With nothing in the live feed yet, the list says **No discussions in the `<crew>` crew since this page opened.** (or names the Moot when no crew is chosen) and links to the Conversations page, which holds the earlier ones for the same Moot and crew.

### Acting on a conversation

The **Actions** menu (the hamburger beside the open conversation's status) holds, in this order: **Show answer details**, **Copy conversation**, **Copy conversation id with the first question**, **Download conversation**, **View discussion**, then **Pause** (or **Resume** while paused) and **Stop** (only while the conversation is running; **Cancel** alone for a question that still waits in the crew's queue), then **Delete conversation**. Each goes through the namespace's door with your token, the same routes `kubectl kmoot` and CrewForge use: `POST /api/v1/discussions/{crew}/{conversationId}/stop|pause|resume` and `DELETE /api/v1/discussions/{crew}/{conversationId}`.

- **What is offered comes from the gateway's state read** (`GET /api/v1/discussions/{crew}/{conversationId}/state`), read again every few seconds while a turn is queued, running or paused and after each action, so Stop and Pause work for a conversation another client started. A question waiting in the queue shows as your own message with "Waiting, 2 questions ahead" under it, and the conversation's header and list badge say Queued (Active while a turn runs) instead of Closed. When the gateway cannot say (an older gateway, or a conversation that is not yours), the page goes by the messages it has.
- **Stop reports what happened**, in the gateway's outcome: "Stopped.", "Cancelled." (the question was still queued), "Nothing to stop", or, for a stop the crew did not confirm, an error that says the work may still be running. A turn you stopped shows as **Stopped** in the conversation, not as an answer, and its thread is listed as Closed.
- **Delete** asks in the page first, in a dialog that names the conversation (**Delete** or **Keep it**), never with a browser dialog; the same dialog serves the Actions menu and the list rows. The gateway then removes the conversation from every store that holds it, and the page shows its report: what was removed from each store (history, ownership, discussion messages, workspace files, coordinator events, scheduled follow-ups, crew memory facts), and what the gateway cannot remove (a question still queued, logs and backups). When a store could not be cleared the gateway answers 500 with the same report; the dialog says which stores and what was removed so far, and **Try again** removes the rest.
- A conversation that is still running answers 409. The page then offers **Stop and delete**, which asks the gateway to stop it first (`force=true`).
- **Acting on someone else's conversation** (see also [Everyone's conversations](#everyones-conversations)) needs the operator right the gateway checks (update or delete on the crew's conversations) and a reason of 1 to 200 characters, sent in the `Kubemoot-Access-Reason` header and recorded in the gateway's audit log. The page asks for the reason when the gateway says one is needed. A conversation that is not yours and that you may not operate on answers as not found.

### Anonymous read-only viewing

`auth.anonymousReadOnly` (`dashboard.auth.anonymousReadOnly` in the operator chart) gives a public read-only view. Unset, it follows the [install mode](../hardened-production-profile/): on in `demo`, off in `production`; set `true` or `false` to choose for yourself. A visitor who has not signed in then sees the read views with the dashboard's own ServiceAccount, which the chart grants the read-only access listed under [Access the dashboard needs](#access-the-dashboard-needs). Such a visitor also reads the fitness reports and component status the operator serves, with the dashboard's ServiceAccount token. Such a visitor can never ask or change anything: the asking routes and the gateway routes need a session, and every method but GET, HEAD and OPTIONS is refused. The default is `false`, and then the chart gives the ServiceAccount only the right to create TokenReviews.

### A workshop instance

The workshop instance (`workshop.enabled`) keeps its port-forward use: it reads with its own scoped, read-only ServiceAccount and has anonymous read-only viewing on. Attendees may still sign in to ask.

## What it shows

The sidebar groups pages by what they cover. The Topology page exists by URL (`/topology`) without a sidebar entry.

The sidebar shows the dashboard's version under the logo. A release candidate (`X.Y.Z-rc.N`) carries an RC badge beside it; a published release shows none.

The info icon next to the version opens the Kubemoot components panel. Its first line, `Kubemoot`, is the release the cluster runs: the version of the operator chart, which the operator writes to the `KubemootConfig` status (`status.release`) and the dashboard reads from there. Below it come the dashboard's own version, the operator version, and the operator's uptime. A cluster whose chart was never stamped with a release reads `development build`. The line reads `not reported` while the operator has not written its status yet, and on an operator too old to report a release. The Copy button puts the panel's lines on the clipboard for a support request.

| Section | Pages | Shows |
|---------|-------|-------|
| Top | Overview, Nodes | Whether something is wrong, and where to look. See [The Overview](#the-overview-page) and [Nodes](#nodes) |
| Messaging | Conversations, Discussions | The conversations people have had with a crew, which you can ask, follow up, stop and delete; Discussions, where the agents deliberate over each question, read-only |
| Squabble | Moots, Crews, Agents, Recruitments, Fitness | The Moot of each namespace you may read, with its door, crews and conditions; crew and agent configuration with the archetype each crew runs on; Recruitments, the agents and sub-crews a crew asked the Moot for (see [Every declared kind](#every-declared-kind)); and fitness suite runs |
| Definitions | Prompts, Skills, Moot archetypes, Crew archetypes | PromptModule contents read as markdown, grouped by [layer](../../concepts/prompt-layers/) (base, archetype, Moot, crew, agent), with an agent's merged result file by file; Skills; the [MootArchetype](../../reference/mootarchetype/) and [CrewArchetype](../../reference/crewarchetype/) each Moot and crew runs on |
| Models | Models, Model servers, Embeddings, Scheduling | ModelServer backends with their calibration (phase and, per model, fit, load time, generation, prompt, and parallel speed; an embedding model shows as skipped and a model that could not be measured as failed, each with its reason and no speeds), Model state, EmbeddingModel configuration, and CrewSchedulingPolicies (Scheduling). A model server's tile and page show its phase and, for a ready server, the engine's own figures (requests running and waiting, key-value cache in use, tokens generated per second, and when they were read; see [Engine health](../../reference/models/#engine-health)); an Unavailable server shows what is missing instead, and a server whose metrics could not be read says "Health unknown since" a time, not that it failed. Model servers belong to the cluster, so the Model servers page lists them all whatever crew is selected. The Models page also lists each ModelServer's catalog (the models a crew selects by label), because crews ship no Model resources |
| Tools | MCP servers, MCP gateways, Catalogs, Quality policies, Reports | MCPServer instances and tools, gateway routing, quality policies, catalog discovery, and quality verdicts |
| Knowledge | RAG Sources, Memory | RAGSource indexing status with document and chunk counts, and crew memory |
| System | Config, NATS, Notifications, Bus accesses | The `KubemootConfig` cluster singleton; what NATS holds against its limits (see [NATS](#nats)); NotificationSinks and BusAccess objects |

### Every declared kind

Every custom resource kind the operator defines has a list page and a detail page, and all of them are read-only: the dashboard shows what is declared and changes none of it. A fitness check of the repository fails a pull request that adds a kind without its pages. Each detail page has the same views as the others: a Description with the kind's own facts and conditions, then YAML, JSON and KYAML.

| Kind | Page | Shows |
|------|------|-------|
| MootArchetype | `/mootarchetypes` | The description, the recruit settings, the files the archetype ships (from its status), its conditions, and the Moots that run on it |
| CrewArchetype | `/crewarchetypes` | The description, roles, signals, phases, recheck, review and ratify settings, the state machine, the files by role, conditions such as `SignalsDeclared`, and the crews that run on it |
| Recruitment | `/recruitments` | The request, its phase, the recruited agents and `conversationEnded`, which says the conversation that asked has ended so the recruits are retired |
| Skill | `/skills` | A skill's description and sources |
| CrewSchedulingPolicy | `/crewschedulingpolicies` | How the model calls of the crews that name it are scheduled, and those crews |
| NotificationSink | `/notificationsinks` | Where notifications go; a URL is shown without its query or credentials |
| BusAccess | `/busaccesses` | What a bus account may do (a cluster resource) |

The crew's page also says which scheduling policy applies (the `SchedulingPolicyResolved` condition) and links the policy it names; a policy's page lists the crews that name it, and a crew archetype's page shows its default scheduling. The crew's page and the Moot's page say which archetype applies (`status.archetype`) and show the message of the `ArchetypeResolved` condition, next to the archetype the spec names. A Moot also lists the crew archetypes its `allowedCrewArchetypes` permits, or says any. An archetype page lists the Moots or crews that use it; when that list cannot be read it says so and leaves the rest of the page.

### Prompts by layer

An agent's system prompt is assembled from files, and the agent's page shows them as files, not as one block. The operator writes each agent's `<agent>-policy` ConfigMap with `system.txt`, one key per other file, and `layers.json`, which names for each file its layer, its PromptModule, and its use (`system`, `turn`, `tool` or `schema`). A **View** menu above the files chooses how they are grouped, and the choice is remembered in this browser. **As sent** (the default) groups the files by when the model receives them: **Every call: the system prompt** (the system files numbered 1 to N by the `position` the operator records for each in `layers.json`, which is the place of the file in `system.txt`; the dashboard never sorts them itself. With an older operator that records no positions the files are not numbered and a line says "Order unknown: this operator does not record positions."; if the numbered files joined do not make the assembled `system.txt`, the numbers are dropped and a line says the order is unverified), **One per turn** (each file with the kind of turn it is for, from its name), **With a tool** and **With an answer (schema)**; the last three say they are not part of the system prompt. **By layer** groups the files by layer, most specific first (agent, crew, Crew archetype with its role, Moot, Moot archetype, base). Each file shows its layer or use, its source module, and, when it took the place of a file from a lower layer, which layer and module it replaced. **Replaced only**, a **Use** menu (All, system, turn, tool, schema) and the file-name filter work in both views. Every file and group shows an estimated token count, and the top line says what a call carries: about X to Y tokens of instructions, the system prompt plus one turn file (smallest to largest); tool and schema files attach only to a call that uses them and are not counted. The numbers are estimates at four characters per token, which is rougher for JSON schemas and for text that is not English; the exact count depends on the model Kubemoot picks for each call. Markdown renders with raw HTML left out, and links keep only web, mail, fragment and relative addresses. **Assembled system prompt**, the third view, shows the `system.txt` the agent runs with. A `layers.json` that cannot be read shows a message and leaves the assembled prompt in view.

A PromptModule's page shows its file, use, layer, archetype, role and agent (the labels `kubemoot.ai/layer`, `kubemoot.ai/archetype`, `kubemoot.ai/role` and `kubemoot.ai/agent`), its content as rendered markdown or source, and the agents that use it: those that list it in `spec.promptRefs` and those that receive it through a layer. The agent's prompt endpoint `/api/kubemoot/agents/<name>/prompt` returns the parsed `layers`, and `?fields=layers` returns only them.

### The Overview page

The Overview answers one question: is something wrong, and where? Every tile has one state from a single health model, one figure and one line under it, and some carry a small bar where a measurement helps. A tile is as unwell as the worst thing beneath it.

| State | Meaning |
|-------|---------|
| Healthy | Everything beneath it is ready |
| Degraded | It works, but something needs a look: a node under pressure or cordoned, a crew not Ready yet, an MCP server Ready with fewer replicas than it asks for, a NATS store near a limit |
| Down | It does not work: the operator or a node is not Ready, a model server failed, NATS is not connected |
| Idle | Nothing is there to run, or nothing is running that should be: a model server with no model loaded (models load on demand), or a node that is cordoned and not Ready |
| Unknown | The dashboard could not read the source. The tile says Unavailable; it never shows a zero in its place |

When anything is Down or Degraded, a **Needs attention** list appears at the top, worst first. Each line names the thing, says what is wrong and opens the page that explains it. It lists real faults only: an operator that is not ready, a model server that has failed (a crash loop, an engine that does not answer, the wrong model) or is not ready for another reason, a node that is NotReady (and not cordoned), under a kubelet pressure condition (MemoryPressure, DiskPressure or PIDPressure) a crew that is not Ready, a discussion that is open with no message for over an hour, a NATS store near a limit, an MCP server that is Ready with fewer replicas than it asks for (servers that point at an external endpoint are not counted, since the operator runs none), and a fitness suite that failed. A failed suite is listed only while it is the newest suite of its crew and finished within the last 24 hours; a newer suite of the crew, or the passing of a day, removes it. Busy CPU or memory is not a fault: the CPU and memory bars stay on the node's tile and the Nodes tile, drawn in a neutral colour, but a node whose CPU or memory is nearly all in use is not listed and does not turn a tile red (a node that is short of resources reports a pressure condition, which is listed). A model server that is `Unavailable` (nothing runs behind its Service right now, for example its node is offline) is not listed either: its tile shows it as Unavailable in a neutral colour with what Kubernetes shows missing, and the Model servers tile does not count it as healthy: the tile shows the ready servers over all of them (for example `1/4`) and a line such as `3 offline: <the server's reason>`. The Models tile counts a model as served only when a Ready model server lists it; models only servers that are not Ready list show as `N not served` and are not counted. Neither is a Needs attention finding. A node that is cordoned while Ready is the owner's choice: its tile says "Cordoned" quietly and it is not listed. A node that is cordoned and not Ready was taken out on purpose (for example an accelerator node whose VM is off while its accelerator is lent elsewhere): it counts as Idle, shows "Offline (cordoned)" on its tile, is not listed, and does not turn the Nodes or Accelerators tiles red. Four or more of one kind in one state become one line that opens the list. With nothing wrong the list is not shown.

The tiles:

| Tile | Figure | Bars |
|------|--------|------|
| Operator | Ready or Not ready, from the operator's own health report; under it the operator's version, how long it has been up, and how many Kubemoot CRDs are registered | |
| Nodes | Ready of all nodes | CPU and memory use of the whole cluster against allocatable (measurements, never warnings) |
| Accelerators | Devices on Ready nodes (available to Kubemoot) of all devices | Busy and memory of the available accelerators, when a [metrics source](#accelerator-busy-and-memory) is set |
| Crews, Embeddings, MCP servers, MCP gateways, RAG sources, Agents | Healthy of all | |
| Model servers | Healthy or idle of all | Accelerator memory in use per server that reports its total |
| Models | The Model resources plus the models the servers list, as the Models page lists them | |
| NATS | Number of stores | File storage in use against its limit, when there is one |

A tile opens the most specific view of what it counts: Operator opens the [operator page](#the-operator-page), Nodes opens the Nodes page with every node, Accelerators opens the Nodes page filtered to the accelerator nodes, and each of the others opens its own list. A line the tile cannot read says so in words (for example `Kubemoot CRDs: your account may not read them`); it never shows a zero in its place. The Overview has the same **Moot** and **Crew** selectors as the other pages: they narrow what belongs to the chosen Moot's namespace, while nodes, model servers, models and embedding models are shared by every crew and always counted in full. A person whose account may not read those cluster-wide kinds (a person with rights in one namespace) sees the tiles they can read for their namespaces, and one plain line under them names the tiles that are not shown because the account may not read them, instead of a tile of "Unknown" for each. A read that failed for another reason keeps its tile, which says Unavailable.

### The operator page

The Operator tile opens a small page for the operator. **Summary** gives the version (the `app.kubernetes.io/version` label of the operator Deployment), the image, the ready replicas of the target, the uptime (since the oldest running operator pod started), the leader (the operator pod that holds the leader-election lease), and a link to **Kubemoot Config**. **Health** gives the operator's own health report and the Deployment's conditions with their reasons and times. **Registered resource types** lists the CRDs of the `kubemoot.ai` group with their kind, scope and versions, which one is stored, and which are not served. The Deployment's YAML, JSON and KYAML are in the view selector.

Every part is read with your own token, on its own. A part your account may not read says so in words (`your account may not read the custom resource definitions`) and is never shown as a zero or an empty list; a part that cannot be read for another reason says that. The Deployment and its pods are readable with the built-in `view` role. The custom resource definitions and the leader lease are not, so the chart ships the ClusterRole `kubemoot-operator-reader` (`get`, `list` and `watch` on `customresourcedefinitions` and on `leases`, nothing else). It is not aggregated into `view`, `edit` or `admin`, which would widen those roles beyond Kubemoot; bind it to the people who should see the whole page. An anonymous read-only visitor reads with the dashboard's own ServiceAccount, which holds neither, so those two lines say they cannot be read.

### Nodes

The Nodes page lists the nodes with the ones that need a look first. A small dropdown beside the title filters them: **All**, **Worker nodes**, **Accelerator nodes** and **Control plane nodes**. A node is a control plane node when it carries the `node-role.kubernetes.io/control-plane` label, and a worker when it does not. It is an accelerator node when it reports any accelerator device (GPU, TPU, NPU or another device plugin resource), whatever the vendor. The choice is in the address (`?role=all`, `worker`, `accelerator` or `control-plane`), which wins, and is remembered per viewer in this browser (localStorage; with storage blocked the page opens on All). A tile always names its role, so it never opens on a remembered one. Each node shows whether it is Ready and why not, the conditions under pressure, CPU and memory in use against allocatable, pods against the node's pod limit, and, on an accelerator node, the accelerator section described under [Accelerator tiles](#accelerator-tiles). A node that is not Ready, cordoned or not, shows its pods as `unknown while the node is offline` instead of the counts it last reported. A node opens its own page: its conditions with their reasons and times, capacity against allocatable against use, its accelerators, the pods on it with their phase and restarts, taints, labels, and the facts that do not change (OS image, kernel, container runtime, addresses). Its YAML, JSON and KYAML are in the view selector. CPU and memory use come from the cluster's metrics API with your own token; where the cluster does not serve it, or your account may not read it, the page says so.

### Accelerator tiles

The accelerator section of a node tile, a node's page, the Overview's Accelerators tile and the Model servers page answers two questions: is this accelerator available to Kubemoot, and is it working right now. Each line means one thing:

| Line | Meaning | Comes from |
|------|---------|------------|
| Type | The accelerator model, memory and device count | The node's feature-discovery labels and device plugin capacity |
| `vllm-rig1 qwen3:14b` | The Kubemoot model server that holds the device and the models it has loaded | The ModelServer status, matched to the pod that holds the device by the server's `serviceRef` or `endpoint` Service (or the node its status names) |
| `Held by <pod>` | A pod that is not behind any Kubemoot model server holds the device | The pods on the node |
| `Free` | No pod holds the device | The pods on the node |
| Busy | Accelerator utilization now, averaged over the node's devices | The metrics source |
| Memory | Accelerator memory in use of the total, summed over the node's devices | The metrics source |
| `Not available to Kubemoot: node offline` | The node is not Ready, cordoned or not; no bars are drawn and its pods read `unknown while the node is offline` | The node's Ready condition |

The tile shows no bar for the share of devices pods have asked for: a model server holds its device for good, so that share reads 100% whether the accelerator is working or idle. When the pods or the model servers cannot be read, the serving line is left out rather than guessed. Busy and memory are never drawn as a warning, because a model server reserves its accelerator memory by design.

#### Accelerator busy and memory

Busy and memory come from an optional metrics source. Set the chart value `metrics.prometheusUrl` (`dashboard.metrics.prometheusUrl` in the operator chart) to a Prometheus that scrapes your accelerator exporter:

```yaml
dashboard:
  metrics:
    prometheusUrl: http://prometheus-operated.monitoring.svc:9090
```

Left empty (the default), the dashboard draws no busy or memory bars, never a made-up 0 or 100%, and says only what Kubemoot knows: what serves the accelerator and which models are loaded. When the value is set but Prometheus cannot be read, the Nodes page says why the bars are missing.

Prometheus cannot carry a Kubernetes identity, so this read is not made as you. The dashboard server reads it with its own network access, asks for node-level accelerator measures only (utilization, memory used and memory free; nothing else is queried), and answers only for the nodes your own token can list, so a node you may not see is not shown. Point it at a Prometheus whose accelerator series you are content for every signed-in person to see at the node level.

The dashboard names these measures generically (accelerator utilization and accelerator memory) and reads them through one adapter per exporter. The NVIDIA DCGM exporter is the first adapter: `DCGM_FI_DEV_GPU_UTIL`, `DCGM_FI_DEV_FB_USED` and `DCGM_FI_DEV_FB_FREE`, with the node taken from the `Hostname` (or `hostname`, `node`) label. Other vendors' exporters (AMD, for example) are added as further adapters; the pages do not change.

### Refresh and resource views

Pages refresh on a timer. A page shows its loading indicator only until its first data arrives; a later refresh runs in the background and swaps the new values in place, and a refresh that fails keeps the last data on screen. A detail page follows its object through the dashboard's watch stream and falls back to the timer only while the stream is down. It takes new data only when the object's `resourceVersion` changed, and what you opened (a prompt file, a layer, an alternatives list) stays open, because the page keeps that choice by a stable id and not in the data. The page never flashes or collapses on an update. Pages that watch the same kind share one stream, so several open pages do not use up the browser's connections.

An agent's page shows the agent as soon as its resource loads; the heartbeat from NATS (read with a short deadline, marked `partial` when the bucket did not finish) fills in when it arrives and is left out when it does not. **Replicas** is the agent's Deployment, ready of target, read as you (`GET /api/kubemoot/agents/{name}/replicas`), so an idle scale-to-zero agent reads 0/0 rather than 0 of 1; the row shows a dash when you may not read Deployments.

An MCP server's tile and detail page show its `spec.description`, a sentence on what the server is for, when the manifest sets one.

An MCP server reached with a key shows **key from Secret `<name>`** (from `registry.authSecretRef`). The dashboard names the Secret and never reads or shows its value.

The Kubemoot logo and **Powered by Kubemoot** open [kubemoot.org](https://kubemoot.org) in a new tab.

### Help, tooltips and focus

A small **(i)** beside a page title, or beside a larger section or concept, opens a short popover with the term and what the page is for. Click it, or press Enter when it has keyboard focus; Escape or a click outside closes it. The (i) has no tooltip of its own and pages carry no subtitle line under the title. A page's own notes, such as the default time range, sit in the same popover.

Tooltips are for buttons and clickable icons only, and only where they add meaning: an icon-only button has an `aria-label` and a tooltip, a text button needs neither. Page titles, tiles, list rows, menu items, fields and selects have none, so a just-opened menu never shows one. A terse small control such as **Mine** gets a short tooltip instead of an (i). A test enforces this.

Every control draws its focus ring inside its own border box, so no scrolling list or table cell clips it.

### Appearance

**Config** has an **Appearance** setting with three choices: **Dark** (the default), **Light**, and **System**, which follows the operating system's light or dark setting and changes with it. The choice is per viewer, kept in this browser (localStorage), and applied before the first paint, so a Light viewer never sees a dark flash. When the browser blocks storage the dashboard is Dark. The light colours keep WCAG AA contrast for text, badges and chips, and the YAML, JSON and KYAML highlighting has its own light colours.

Every card in a list (agents, crews, Moots, nodes, models, servers and the rest) behaves the same way: the name is a link stretched over the whole card, so a click anywhere opens the object's page, and a link inside the card (a crew name on a Moot card) keeps its own target. The keyboard has one tab stop for the card, its name, then the inner links, and a ring shows on the whole card when the name has focus. A Moot whose namespace has no readable Moot object has no page, so its card is plain and not clickable.

### Description, YAML, JSON and KYAML

Every detail page (every Kubemoot kind, a Moot and a Kubernetes node included; a test fails when a detail page lacks it) shows one resource and has one small selector at the top right, under the title: **Description** (the default), the page as described above, **YAML**, **JSON** and **KYAML**. The choice is in the URL (`?view=yaml`, `?view=json` or `?view=kyaml`; the Description leaves no parameter), so a link opens the view directly, and a link made with the older `?tab=yaml` still opens the YAML.

KYAML is the Kubernetes dialect of YAML that `kubectl get -o kyaml` prints (Kubernetes 1.34 and later, KEP-5295): braces and brackets instead of indentation, every string double-quoted, keys bare unless they could be read as another type, a trailing comma on every entry, and a `---` header. The dashboard writes it with a small encoder that follows the reference encoder (`sigs.k8s.io/yaml/kyaml`), and tests compare its output with `kubectl`'s byte for byte; it sorts keys, as `kubectl` does. YAML, JSON and KYAML show the resource as Kubernetes returned it, read-only, in a monospace block with line numbers and syntax colors. Long lines scroll sideways rather than wrapping, and the block is reachable by keyboard. Beside the selector, in the text views, a small **View options** menu holds **Copy** (it puts exactly the text shown, in the format shown, on the clipboard and reads **Copied** for a moment) and **Show managed fields** (`metadata.managedFields` is hidden by default; the item appears only when the resource has any). Everything else, including `status`, is shown. The values are never changed, except that the contents of a Secret (`data` and `stringData`) are never shown; none of the Kubemoot kinds hold one.

The fitness suite list links each suite's name to its own page with these views. A node's page has the same selector.

### Hover actions and row menus

A message and a list row show a small icon bar while the pointer is over it or keyboard focus is inside it; the icons are real buttons with names and short tooltips, and the keyboard reaches them whether or not the bar is showing, and on a touch screen, which has no hover, the bar is always shown.

| Where | Icons |
|-------|-------|
| A question or an answer in an open conversation | **Copy** (that message's text). The question also has **Edit**, which puts it in the ask field, with the cursor at its end, to send as a follow-up (offered when you are signed in) |
| An agent's message in Discussions | **Copy** |
| A row in Conversations or Discussions | **Copy id** (the id with the first question) and, when you are signed in, **Delete conversation**, which asks first in a dialog naming the conversation, then deletes it through the crew's gateway as you; a running conversation offers **Stop and delete**, and someone else's conversation asks for a reason |

A fitness run row and a crew card have a **...** menu of the same kind, described under [Fitness](#fitness) and [Crews](#crews).

### Status colors

| Badge | Meaning |
|-------|---------|
| Green | Ready or loaded |
| Yellow | Pending or pulling |
| Red | Error or failed |
| Gray | Status unavailable |

### Discussions

Discussions is the read-only page where the agents deliberate over each question. A link of the form `/moot?thread=...` redirects to `/discussions` (the query string is kept); `/moot` itself is the [Moot page](#the-moot). Each deliberation shown there is a discussion, the term the [concepts docs](../../concepts/conversations-turns-and-threads/) use, and it is carried by a thread. The page is a two-panel thread viewer. The left panel lists threads, newest first, each tagged with its crew and channel. The right panel shows the message timeline for the selected thread: the question, each agent's contribution, and the synthesis. The page shows the live feed only: the threads that start or continue while it is open, with no replay of what was published before, and the page's (i) help says so. The dashboard reads the bus as an observer that holds no stored data, so an earlier conversation is read in the Conversations page, through the Moot door. A thread that began before the page opened appears when its next message arrives, with the messages seen from then on. A link to a thread the feed has not carried (the **View discussion** action of an older conversation) opens the newest thread instead; read the older conversation's answer in the Conversations page. A small button beside the title hides the list so the open thread takes the full width, and shows it again; the choice is per viewer and per page, kept in this browser (localStorage), and the button is a real button, reached and worked by keyboard. The list always shows when nothing is open beside it. The Conversations page has the same button.

The conversation view shows the question, a **subcommittee line** naming the agents the coordinator convened with a short reason for each, every agent's position, and the synthesis. Token counts, timings, the triage result, the thread close, placement, and work after the answer sit in a **debug layer** that is off by default. The bug icon in the thread toolbar turns it on and off; its tooltip says how much more it shows, and the dashboard remembers the choice per viewer. The rest of this section describes what the layer shows.

The timeline shows the date and time once, when the thread started, and each message after that as the time since the start, such as `+1m12s`; hover over it for the exact time. Each agent's contribution shows what its messages carry:

- **triage**: from the agent's `triaging` message to its `evaluating` message, or to its signal when it never evaluated
- **evaluation**: from the agent's `evaluating` message to its signal
- **inference**: the time spent in model calls. The pale prefix of the bar is the time to first token: the model reading the prompt, plus loading the model when the call was cold (the tooltip then says "including the model load"). Older messages that recorded only a model load time show it as a load.
- **tokens** in and out, the **model** the call ran on, and the **accelerator** (the ModelServer) that served it

`kubectl kmoot conversation` derives triage and evaluation the same way, so the two agree. A thread ends with the time it was answered and a summary of how the answer was made: total time, time to the first signal, the agents the coordinator convened and those that stood aside, each agent's latest signal by kind, agent and coordinator tokens, and the models and accelerators used. A field a message does not carry is left out rather than shown as zero, so older threads show only what they recorded.

When the coordinator closes a thread, a **Placement** panel follows the summary. It lists every model call the scheduler placed, in call order, and shows what the scheduler predicted against what the call measured. A line above the rows gives the number of calls, how many each policy placed, and the mean absolute error of the predicted totals. Each row shows:

- the agent (or the coordinator), the phase of the thread the call belonged to, and the model and accelerator it ran on as `model@server`
- the policy that placed it as a badge: **learned** (the scheduler's learned history), **algorithm** (the built-in rules), or **shadow** (the algorithm placed it while the learned policy only recorded what it would have chosen)
- a **cold start** badge when the model had to be loaded, and the reason the scheduler gave
- the predicted and measured total time, with the signed error and the relative error; a positive error means the call took longer than predicted. When the call measured a time to first token, that is compared the same way
- "no prediction" for a call the scheduler made no prediction for, such as a shadow call

Select **alternatives considered** on a row to see the other placements the scheduler weighed, each with its predicted total split into waiting, loading, reading the prompt and generating, and whether it was warm and could start at once. A thread whose receipt carries no placement calls shows no panel.

An open discussion shows the question, then the crew's answer, then the span graph (when on) and the messages. The answer comes first: it is the synthesis with the time it took, any "some sources could not be reached" note, and a collapsed **How this answer was made** summary. With no answer the panel says so plainly: still working, stopped, failed with the reason, or, for a turn [closed as not answered](../../concepts/signals-and-protocol/#no-answer), "No answer." followed by what the asker was told. A small status icon says whether the discussion is active, answered, failed or stopped; its tooltip also gives the crew version (without the build suffix) and who started it. The channel shows beside it only when it is not `general`. One **Actions** (hamburger) menu holds **Show timeline**, **Debug detail**, **Copy discussion** (as Markdown), **Copy thread id with the question**, **View associated conversation** (only for a thread that belongs to a conversation; it opens that conversation on the Conversations page), **Download conversation** (see [Downloading conversations](#downloading-conversations)), The menu works from the keyboard: arrow keys move between items, Escape closes it. The page cannot start, answer, pause, stop or replay a discussion. Each message has a **Copy** icon on hover, and each list row has **Copy id** and, when you are signed in, **Delete conversation** (see [Hover actions and row menus](#hover-actions-and-row-menus)).

Discussions only reads the discussion: to ask, follow up, stop, pause or resume, use the Conversations page, which links here with **View discussion** (for a conversation of several turns, the latest turn's thread); only deleting a conversation is also offered on its list rows. Its open-thread header is laid out like the Conversations page: the crew, the status, and the toolbar.

The span graph draws one bar per agent from its first to its last message. Each bar names the ModelServer that ran the agent's latest call, taken from the placement the messages carry. A server the scheduler weighed but did not choose is not named, and the label of an agent's static endpoint, which a message sent without a placed call carries, is not shown as a server. A thread started straight on the bus, such as a smoke test, may carry messages with no timestamp. The graph draws the agents whose start and end are known and labels each of the others "no timing recorded" instead of drawing a bar.

### Everyone's conversations

The door lists only your own conversations. A person who holds `list` on `crews/conversations` in the namespace (the ClusterRole `kubemoot-conversation-reader`) also sees **Everyone's conversations** under the **Filters** toggle of the Conversations list; a person without the right does not see it. Choosing it asks for a reason of 1 to 200 characters, which is required, and the prompt says the read is logged. The dashboard then asks the door for every caller's conversations of the chosen crew (`GET /api/v1/discussions/{crew}?all=true` with the reason in the `Kubemoot-Access-Reason` header, the call `kubectl kmoot conversation list --all --reason` makes), and the door checks the right again and records the reason in its audit log. The list then shows each owner's pseudonymous id (a person's own list shows none), and a note under the search says which reason is open, whether the **Filters** toggle is collapsed or open; **Back to mine** closes it. In an open conversation of another caller, the question bubble names the owner (for example **Owner 7987f764**) and never says **You**; **You** stays on the person's own conversations. The view and its reason are kept for the browser session (sessionStorage), per person and per crew, so leaving the page and coming back does not close it; every list load still sends the reason to the door, and signing out forgets the view. Reading another caller's conversation passes the same reason on. The view is for the chosen crew only and ends when you choose another crew. The dashboard decides nothing about the right: a 403 or 404 from the door is shown as it is.

### The Moot

The **Moot** page lists the [Moots](../../reference/moot/) whose namespace you may read crews in, one card each. A Moot is a project's one door, and it owns one namespace: it says who may ask, where conversations are kept and which crews answer. The card names the Moot (and its namespace when that is another name), the door address the Moot publishes (`status.doorAddress`), the crews of the namespace (each links to its page) and the Moot's conditions: **Ready**, **Authentication**, **Bus** (with its message, so a bus account that is not signed says why) and **Store**. A condition the operator has not recorded shows as Unknown. The Moot's name opens its own page (`/moot/<name>`, which needs no namespace in the address), with the Description, YAML, JSON and KYAML views.

The list is read with your own token. A namespace with crews whose Moot the list does not show is a card that says so, and when the list itself is refused or fails every namespace says so too; none goes missing. In the top bar the same namespaces are the **Moot** selector.

### When something fails

Every error the dashboard shows has two small buttons beside it. **Copy report** puts a plain-text report on the clipboard (a text box to copy by hand appears when the browser refuses the clipboard). **Open an issue** opens a new GitHub issue with the same report in its body; you read and edit it first, and nothing is sent unless you submit it.

The report holds the error message, what the dashboard was doing (the method and route path of the call, such as `GET /api/kubemoot/crews`), the HTTP status when the server answered, a likely reason, the dashboard page path, the time, your browser's user agent, and the Kubemoot, dashboard and operator versions the System info popover shows. It never holds a query value (names of people or namespaces), your session cookie, a token, or any response body beyond the error message itself.

When the dashboard server cannot be reached at all, for example because a `kubectl port-forward` dropped when the dashboard was redeployed, one banner at the top says "Connection to the dashboard server lost" with the same buttons, in place of an error on every panel. It clears itself when a request to the dashboard succeeds again; reconnect the port-forward and the pages recover.

### Filters

Each page declares one **scope**, by who owns what it shows, and the top bar follows it. A page of one object (a detail page) has the scope of its list page and never filters itself: the object is named in its address.

| Scope | Top bar | Pages |
| --- | --- | --- |
| `crew` | **Moot** and **Crew** selectors | Overview, Conversations, Discussions, Crews, Agents, Recruitments, Fitness (suites and tests), Memory, Prompts, Skills, Scheduling, Topology |
| `moot` | **Moot** selector only | RAG sources, MCP servers, Notification sinks, Bus accesses (they belong to a namespace and may serve several crews) |
| `namespace` | **Namespace** menu | Models, Model servers, Embeddings, MCP gateways, Catalogs, Quality policies, Reports (shared infrastructure that can live outside any Moot, in the operator's namespace) |
| `none` | no filter | Moots, Moot archetypes, Crew archetypes, Nodes, Config, Operator, NATS, Sign in |

The Moot and Crew choice is one shared state, so moving between crew pages keeps it; the Namespace menu keeps its own choice. The Moot list holds each namespace you may read, named by its Moot (and by its namespace too, when the pattern made them differ: `pilot (moot-pilot)`); choosing one narrows the Crew list to that namespace's crews. On a page that lists objects (the list pages of the declared kinds and Fitness) each selector also offers **All**: all crews of the chosen Moot, and, only when your own token may list across namespaces, all Moots. The other pages act on one crew and always have one chosen; a choice of All gives way to the first Moot and crew there. The choice is in the page address (`?moot=<namespace>&crew=<crew>`, which wins on a first visit) and is remembered per viewer in this browser (localStorage). A choice that no longer exists (a crew removed, a namespace you lost the right to read) gives way to the first that does. A person who may read no Moot sees "No Moot you may read".

Choosing a crew narrows a list to that crew's objects, read from what each object already carries: the `kubemoot.ai/crew` label (agents), `spec.crewRef` (fitness tests and suites, scheduling policies), `spec.crew` (recruitments), and the `spec.promptRefs` of the crew and its agents (prompt modules of the crew and agent layers). An object no crew owns, such as a skill or a base, archetype or Moot prompt module, stays listed under any crew of its Moot and is marked **shared**. The Prompts page also lists the shared modules of the operator's namespace that the agents in view receive: under a chosen crew, those of that crew's agents; under a chosen Moot with Crew All, those of any crew of the Moot. What an agent receives is read by the dashboard server, in one call, from each agent's merged layer map (`layers.json` of the `<agent>-policy` ConfigMap, read with your token), and read again on each refresh; a shared module no agent receives is not listed. Where you may not read an agent's ConfigMap, every base and archetype module of the operator's namespace stands in for it, and a quiet line on the page says how many agents' layers could not be read. The **Layer** menu filters within the result. Nothing links a skill to a crew (no agent or crew field references skills), so every skill is shared.

### The namespace menu

The list pages of shared infrastructure have a **Namespace** menu in the top bar in place of the selectors. The menu holds **All namespaces**, which lists across namespaces with your token, and each namespace you may read that holds a crew. On the Models, Model servers, Embedding models and MCP catalogs pages it also holds the operator's namespace, where the [shared catalog](#what-a-person-needs) lives, whenever your own token may `list` that kind there; a person who may not list across namespaces lands on the operator's namespace on those pages, and one who may not read the catalog sees a plain message that it is not readable with their access. **All namespaces** is offered, and is the default, only when your own token may `list` Crews across namespaces (the `kubemoot-viewer` role grants every Kubemoot kind together, so Crews stand for them all); otherwise the default is your first readable namespace and no cluster-wide call is made for you, so a person with rights in one namespace never sees a list that failed. The choice is in the page address (`?namespace=<namespace>`, no parameter for all namespaces), which wins over the default, and it carries from one of these pages to the next. A namespace you may not read, or All for an account that may not list across namespaces, gives way to the default. A person who may read no namespace sees "No namespace you may read". The page of one resource still opens with the namespace in its link.

### NATS

The tile on the Overview and the **NATS** page under System show whether the message bus answers. The dashboard connects as the cluster account's `observer`, which reads only the live feed and holds no stored data, so it can say what the server reports and nothing about what the stores hold. Everything is read, nothing changes, and the numbers refresh on the dashboard's refresh interval.

**Tile.** Connected or not (with the reason when not) and the server version.

**Page.** Connected or not, with the reason when not, and the server: its version and name, and the uptime and connection count when the server's monitoring port (`NATS_MONITOR_URL`, else port 8222 of the NATS host) answers; without it they read as absent. In place of the streams, key-value buckets, object stores, account limits and per-crew usage the page says they are read through the crew's door only.

**Stored data comes through the door.** A conversation's history and turns, a crew's memory, workspace files and fitness artifacts are read through the namespace's [Moot](../../reference/moot/) door as you, on the pages that show them (Conversations, Discussions, Memory, Fitness). The dashboard keeps no per-crew history read of its own. The history, key-value, stream and crew endpoints of the NATS page (`/api/nats/history`, `/api/nats/kv`, `/api/nats/stream`, `/api/nats/crews`) answer 501. What each store holds and who owns it is in [Data ownership](../data-ownership/#every-store-kubemoot-creates), and a test in the dashboard keeps `dashboard/src/lib/nats/nats-stores.json` and that table in agreement.

### Memory

Shows what is remembered, in three scopes, for the crew selected in the top bar (the same crew picker Discussions uses). Each scope is its own section, with an (i) note on what it holds:

- **Moot.** Facts every crew of the Moot shares. A crew does not write them directly: they are what a crew had learned about the project when it retired, moved up to the Moot.
- **Crew.** The selected crew's own working memory, written by its agents while they work.
- **Person.** What is remembered about you, shown only to you, from every crew of the Moot. It exists only when the installer keeps facts about people, and it is erased across the whole Moot when you ask.

Facts are stored as a topic, a key and a value; the least recently used are dropped over time. A scope with no facts says so. All three come from the Moot's [store](../../reference/moot-store/) through the door, as you. The page only reads: facts are written by the crew's agents, or by you with `kubectl kmoot memory`.

**Download my memory** saves your Person facts, from every crew of the Moot, as a JSON file. It goes through the door as you, because only the door may export a person's scope; the dashboard and the operator cannot read it.

**Export** (shown whenever a crew is selected) downloads the crew's memory as a zip, and **Export Moot** (shown when the Moot holds facts) downloads the Moot's the same way, through the crew you picked, the one the request comes through. Each is a zip in the OMPI (Open Memory Protocol Initiative) interchange format, working spec v0.6: a manifest and one memory object per fact. The operator builds the file from the Moot store; the dashboard only relays it and never maps facts to the format itself. The export is always screened: a fact whose topic, key or value holds a credential is left out. Before you download, the panel shows what the export holds and a table of what it left out, each entry named by its key (an opaque id such as `<namespace>.<crew>.#1a2b3c4d` when the key itself held the credential) and the reason, for example the shape of the credential. It never shows a fact's text. The dashboard has no unscreened export: it calls the operator with its own service account, not your identity, so it cannot decide what you may see beyond the namespace scope. The export is the same for kmoot, which runs with your own credentials and offers no unscreened export either. The same namespace scope as the rest of the page applies; a crew outside it answers 404. The dashboard sends its service account token to the operator, which checks it with a TokenReview and allows the export only when that identity may `get` the Crew (a SubjectAccessReview); the dashboard's ClusterRole already grants read on every Kubemoot kind. A caller without a valid token is refused (401) and one without that access is refused (403), so a pod that can reach the operator's report port cannot read a crew's memory. Every other report endpoint is checked the same way; see [The operator report service](#the-operator-report-service).

**Import** and **Import Moot** (beside Export) add the facts of an OMPI export, the zip Export downloads, to the crew's memory or to the Moot's. Choosing a file first runs a dry run: the panel shows how many facts would be added, replaced or are already there, how many are refused with the reason for each (a credential, a forgotten memory, a person the Moot does not keep, a field the spec requires), and how many forgotten memories (tombstones) it honored, and writes nothing. **Confirm import** then imports for real and the facts appear in the tables. The dashboard sends the file with your own token, never its service account, so you need `update` on the Crew (or on the Moot for the Moot's scope); signed out or read-only visitors cannot import. It never reads the format itself: the operator does ([memory API](../../reference/memory-api/#import)). The Moot's import goes through the crew you picked, the one the request comes through. The page has no person import: your own memory is imported through the Moot's door.

### Conversations

Your questions and the crew's answers. The page has the same layout as Discussions: the title with its **(i)** top-left, the filter bar and the list of conversations on the left (each titled by its first question), and the open conversation on the right under a header with the crew, the status, a copy icon and one **Actions** menu. The **+** button beside the title starts a conversation; with none chosen the newest one opens. The open conversation shows every turn of the conversation in order, each your question then the crew's answer (markdown), with one compact field at the bottom to follow up; it updates live as the crew answers. A follow-up is a new thread under the same conversation, and the page merges them, so the list has one entry per conversation. Each list entry and the open conversation's header name the crew. The open conversation is in the page address (`?conversation=<id>`), so a link shares it and a reload keeps it, and opening one never changes the top-bar **Moot** and **Crew** selectors, which stay as you set them. Nothing of the agents' internal discussion appears here; **View discussion** shows the consensus messages and statistics. See [Asking a crew](#asking-a-crew) and [Acting on a conversation](#acting-on-a-conversation).

The checkbox beside each conversation in the list (with a crew selected) selects several for one **Download N conversations**; see [Downloading conversations](#downloading-conversations).

**Show answer details** in the Actions menu is off by default and the dashboard remembers the choice per viewer. When it is on, each answer shows the time from the question to the answer and the tokens used: the agents' tokens plus the coordinator's. A figure the thread did not record is left out. To watch raw NATS subjects, use `kubectl kmoot` or the NATS tooling directly. When the dashboard cannot read its own version, the sidebar and an exported discussion say "version unknown".

The older address `/messages` redirects to `/conversations`.

### Crews

One card per crew, linking to the crew's detail page. The dashboard does not add crews: create them with CrewForge or `kubectl kmoot`. Each card has a **...** menu with **Open**, **Copy name** and, when you are signed in, **Delete...**; the same **Delete...** is in the menu on the crew's own page. Deleting asks first, in the page, naming what goes: the crew, its agents, its discussion history and working memory, its role bindings, and its namespace when it asked Kubemoot to manage it. It then deletes the Crew resource as you (`DELETE /api/kubemoot/crews/{name}?namespace=`, which sends the delete to the Kubernetes API with your token) and the operator's finalizer does the cleanup. When your RBAC does not allow `delete` on `crews` the dialog says so plainly (403), and when the crew is already gone it says that (404). The card reads **Deleting** until the operator has finished and the live update drops it. A crew that a Helm or GitOps release manages is created again by that release.

The crew's page lists its agents with a **Context** column: the characters of the agent's system prompt and tool definitions (and how many tools), and per model the prompt tokens its server counted, the latest call and the mean of recent calls. The heading shows the crew's totals and how many agents they cover; the (i) beside it explains the figures. An agent that has not reported says so, and a model whose server returns no token count shows none. The dashboard shows the [Crew status](../../reference/crew/#what-the-crew-reports-about-its-context) as it is and computes nothing.

### Reports

MCPServerReport quality verdicts (`use`, `caution`, `avoid`) with the evaluation history, and any verdict an administrator pinned. One card per report links to the report's page (`/mcpreports/<name>`), which shows its status and spec and offers Description, YAML, JSON and KYAML; the **+** button on a card still expands its summary and trial history in place. Pinning and unpinning a verdict is `kubectl kmoot mcp report pin REPORT --verdict use|caution|avoid` and `kubectl kmoot mcp report unpin REPORT`; both run with your credentials, so they need `patch` on `mcpserverreports`.

### Fitness

CrewFitnessSuite runs and their scores. A run is controlled with `kubectl kmoot fitness pause|resume|stop SUITE -n NAMESPACE`, which set `spec.suspend` (pause and resume) or `spec.cancel` (stop) (see the [CrewFitnessSuite reference](../../reference/crewfitnesssuite/#pause-resume-and-stop)). Each run row has a **...** menu: **Open**, **Copy summary** (the suite name and its run summary as Markdown text), **Download XLSX** (the report, when the run has one) and, when you are signed in, **Delete...**. Deleting asks first, in the page, naming what goes: the run, its iteration results, transcripts and scores, and its XLSX report. It then deletes the CrewFitnessSuite as you (`DELETE /api/kubemoot/crewfitnesssuites/{namespace}/{name}`, sent to the Kubernetes API with your token); the operator's finalizer removes the report and artifacts, and the owned CrewFitness resources go with it. The row reads **Deleting** until the operator has finished and the live update drops it. The dialog answers 403 plainly when your RBAC does not allow `delete` on `crewfitnesssuites`, and 404 when the run is already gone; a visitor who has not signed in is refused with 401, and a delete never reaches the cluster with the dashboard's own ServiceAccount. The status badge reads `Pausing` while a paused suite's last iteration finishes and `Stopping` until the operator applies a stop.

The **Realm** column shows what each run ran on, as a short label built from the model servers, models, versions, agent resources and isolation the run recorded. Under it the page warns when the realm differs from the previous run of the same crew (naming the parts that differ, including `timeScale`), when the run recorded no realm, when something changed between the start and the end of the run, and when other suites ran at the same time. A warning means the two scores are not comparable. See [Realm](../../reference/crewfitnesssuite/#realm-what-a-run-ran-on).

### Downloading conversations

The Conversations page and Discussions can download the conversations of a crew as a zip. The operator builds the zip from the stores it reads, the same file `GET /conversation-export/{namespace}/{crew}` returns (see [Taking a conversation away](../data-ownership/#taking-a-conversation-away)); the dashboard relays it and keeps no copy. The file name comes from the operator: `<crew>-conversation-<id>.zip` for one conversation, `<crew>-conversations.zip` for several. The zip holds the turns, the discussion messages of each turn (screened), the receipts and workspace files still stored, the crew memory learned in that conversation (screened), and a manifest. The times are written in your browser's time zone.

- **One conversation.** Conversations and Discussions have **Download conversation** in the **Actions** menu of the open item. A thread from before conversations were recorded on it has no conversation ID and shows no button.
- **Several.** Conversations lists a checkbox beside each conversation beside each conversation. Ticking some shows **Download N conversations** above the list; the answer is a zip of zips with a manifest that lists every conversation as included, refused, expired or failed. A download is for the chosen crew.

The same namespace scope as the rest of the dashboard applies (a crew outside it answers 404). The dashboard asks the operator with its own service account token, which the operator checks with a TokenReview and a SubjectAccessReview that the account may `get` the Crew; the dashboard's `ClusterRole` already grants that, so the export needs no extra access. The route answers 400 for a missing or invalid ID (or more than 50), 403 when the operator refuses, 404 when the operator holds no such conversation, 503 when conversation export is not available, and 502 when the operator cannot be reached or fails. An `allowUnscreened` parameter is refused, as in the memory export.

The export decides who may take a conversation in one place in the operator. Today that rule is the access already checked for the crew. When the export checks the conversation's owner (a conversation belongs to the caller who started it on a crew whose gateway verifies callers), the dashboard's service account is not that owner, so a conversation with an owner is refused to it and listed as `refused` in the manifest, unless the account is given the operator role that may read other callers' conversations (`kubemoot-conversation-reader`, bound to no one by default). The chart does not bind it, and the dashboard stays read-only and unprivileged; to take away a conversation a person owns, that person uses their own credentials.

### Models

The Models and Model servers pages show state only. Removing a model from the catalog is `kubectl kmoot delete model NAME`; the dashboard changes nothing. See [Where changes are made](#where-changes-are-made).

## Where changes are made

| What you want to do | Where to do it |
|---------------------|----------------|
| Ask a crew a question, or follow up in a conversation | The Conversations page when you are signed in, `kubectl kmoot conversation ask CREW "question" [--conversation-id ID]`, or **Ask** in CrewForge |
| Ask a past conversation's first question again | `kubectl kmoot conversation replay CREW ID` |
| Stop, pause, resume or delete a conversation | The Conversations page when you are signed in (the **Actions** menu), or CrewForge |
| Add, edit, delete or clear a crew memory fact | `kubectl kmoot memory add\|edit\|delete\|clear CREW ...`. Read memory with `kubectl kmoot memory export CREW` |
| Delete a crew | The Crews page or the crew's page when you are signed in (**Delete...**), or `kubectl kmoot delete crew NAME -n NAMESPACE` |
| Pause, resume or stop a fitness suite | `kubectl kmoot fitness pause\|resume\|stop SUITE`, or the fitness controls in CrewForge |
| Delete a fitness suite run | The Fitness page when you are signed in (the row's **...** menu), or `kubectl kmoot delete crewfitnesssuite NAME -n NAMESPACE` |
| Pin or unpin an MCP server report verdict | `kubectl kmoot mcp report pin REPORT --verdict use\|caution\|avoid` and `kubectl kmoot mcp report unpin REPORT`; read reports with `kubectl kmoot mcp report list` and `kubectl kmoot mcp report get` |
| Start a fitness suite run from a manifest | `kubectl kmoot apply -f SUITE.yaml -n NAMESPACE` |
| Delete a model from the catalog | `kubectl kmoot delete model NAME` |
| Load a model | Not offered. A model loads on demand when a crew needs it |
| Unload a model | No command yet |

Every command that changes something runs with your own credentials and accepts `--dry-run`, which has the API server check the change and your access and store nothing.

Asking a crew, and stopping, pausing, resuming or deleting its conversations, are changes the dashboard makes for you through the crew's gateway with your own token. Deleting a crew or a fitness run is the one change it makes through the Kubernetes API, also with your own token, so your RBAC decides; it deletes the resource and the operator's finalizer cleans up. The others stay in `kubectl kmoot`; offering them in the dashboard under your rights is a later step.

## Access the dashboard needs

While people sign in, the dashboard's own ServiceAccount holds one right: `create` on `tokenreviews` (authentication.k8s.io), to check a pasted token. People read with their own token, so their access is whatever their RBAC grants. The read-only grants below are created only when `auth.anonymousReadOnly` is true (the instance then reads with its ServiceAccount for visitors who have not signed in); the chart creates a `ClusterRole` (`kubemoot-dashboard-reader`) with these grants:

| Resources | Verbs | Why |
|-----------|-------|-----|
| `nodes`, `namespaces`, `pods` | get, list, watch | Node and namespace views, pods per node |
| `nodes` (metrics.k8s.io) | get, list | Node CPU and memory use |
| `pods/log` | get | Log access |
| `configmaps` | get, list | Agent prompt bundles for the Agent detail page |
| `deployments` (apps) | get, list, watch | Operator version in the Kubemoot components panel and on the operator page |
| All `kubemoot.ai` resources | get, list, watch | Every Kubemoot page |

Every grant is read-only apart from the TokenReview right (and `rbac.crewNamespaceDiscovery`, on in `demo` and off in `production`, adds `list` on `crews` for the ServiceAccount): a test fails if the chart's `ClusterRole` or `Role` holds any other verb than `get`, `list` and `watch`. The server also makes no write to the Kubernetes API or NATS, apart from the short-lived read consumers it opens to read history and list objects. The dashboard never reads or displays Secret values. The container runs as a non-root user with a read-only root filesystem.

### The operator report service

The dashboard reads the component status, the fitness report download, and the crew memory export from the operator's report service (port 8082). That service serves TLS with a certificate the install CA signed ([encrypted calls that carry credentials](../encrypted-internal-calls/)), and the dashboard verifies it against that CA (`installCA.configMap`, mounted from the ConfigMap the operator publishes), so the token never crosses the pod network in the clear. Any pod can reach the port, so every endpoint except `/healthz` requires a bearer token. The operator checks it with a TokenReview, then asks the API server with a SubjectAccessReview whether that identity may make the access the endpoint equals:

| Endpoint | Access checked |
|----------|----------------|
| `/report/{namespace}/{suite}` (fitness report) | `get` the CrewFitnessSuite in that namespace |
| `/memory-export/{namespace}/{crew}` | `get` the Crew in that namespace |
| `POST /memory-import/{namespace}/{crew}` | `update` the Crew in that namespace (`update` the one Moot that owns the namespace, by name, with `scope=moot`: the cluster-scoped `moots` resource, which the "Moot owner" role grants); see the [memory API](../../reference/memory-api/#import) |
| `PUT` or `DELETE /memory/{namespace}/{crew}/facts/{topic}/{key}`, `DELETE /memory/{namespace}/{crew}` | `update` the Crew in that namespace (`update` the one Moot that owns the namespace with `scope=moot`); see the [memory API](../../reference/memory-api/) |
| `/moot-memory-export/{namespace}` | `get` Crews in that namespace, the right that makes the Moot theirs in the Moot list: the Moot's own memory, for a Moot with no crews; see the [memory API](../../reference/memory-api/#a-moot-with-no-crews) |
| `POST /moot-memory-import/{namespace}`, `PUT` or `DELETE /moot-memory/{namespace}/facts/{topic}/{key}`, `DELETE /moot-memory/{namespace}` | `update` the one Moot that owns the namespace, by name, as the same `scope=moot` routes above |
| `/conversation-export/{namespace}/{crew}?id=...` | `get` the Crew in that namespace; see [Taking a conversation away](../data-ownership/#taking-a-conversation-away) |
| `/componentstatuses` | `list` ModelServers in all namespaces |
| `/moots` (the Moot list) | `list` `moots` in the `reports.kubemoot.ai` group, then `get` Crews in each Moot's namespace: only the Moots whose namespace the caller may view are listed; see [Listing Moots as a person](../../reference/moot/#listing-moots-as-a-person) |

The conversation export alone also admits a person a crew's service token verifier vouches for: a token the API server does not know is tried against that crew's `serviceTokens`, and the person may export only the conversations the owner record names them for (see [who is asking](../../concepts/who-is-asking/#the-operators-report-service)). A caller whose kubeconfig has a client certificate and no token has nothing to send to this service: mint a ServiceAccount token for it, or use the [aggregated report API](#the-aggregated-report-api).

The component status reports the operator, NATS, and how many ModelServers are ready. The ModelServer count is the only part that comes from cluster objects and it spans namespaces, so listing ModelServers is the narrowest access that fits it. The dashboard sends the signed-in person's own token on every call, so their RBAC decides; for an anonymous read-only visitor it sends its service account token, which the `kubemoot.ai` read grant above covers. A call with no valid token answers 401 with the header to send (`Authorization: Bearer <token>`), one whose identity lacks the access answers 403, and a service started without an authorizer answers 503 rather than serving. Any other client of these endpoints, such as a script in a pod, sends its own service account token and needs the same access; `kubectl kmoot` and CrewForge reach the same handlers through the aggregated API below, which is what lets them use memory export and edits with any kubeconfig.

### The aggregated report API

With `reportsAPI.enabled: true` (off by default) the operator serves the same endpoints as the aggregated API `reports.kubemoot.ai/v1alpha1`, on a second TLS listener (`reportsAPI.port`, default 8444) behind an APIService and a Service. The API server authenticates the caller with whatever their kubeconfig holds and forwards the result over mutual TLS, so a client-certificate or OIDC kubeconfig works and the caller's own RBAC decides. The access checked for each report is the one in the table above. The paths:

| Path under `/apis/reports.kubemoot.ai/v1alpha1` | Same as |
|---|---|
| `/namespaces/{namespace}/crews/{crew}/memory-export` | `/memory-export/{namespace}/{crew}` |
| `POST /namespaces/{namespace}/crews/{crew}/memory-import` | `/memory-import/{namespace}/{crew}` |
| `PUT`, `DELETE /namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}`, `DELETE /namespaces/{namespace}/crews/{crew}/memory` | the memory edit routes of the [memory API](../../reference/memory-api/) |
| `/namespaces/{namespace}/moot-memory-export` | `/moot-memory-export/{namespace}` |
| `POST /namespaces/{namespace}/moot-memory-import` | `/moot-memory-import/{namespace}` |
| `PUT`, `DELETE /namespaces/{namespace}/moot-memory/{topic}/{key}`, `DELETE /namespaces/{namespace}/moot-memory` | `/moot-memory/{namespace}/facts/{topic}/{key}`, `/moot-memory/{namespace}` |
| `/namespaces/{namespace}/crews/{crew}/conversation-export?id=...` | `/conversation-export/{namespace}/{crew}` |
| `/namespaces/{namespace}/crewfitnesssuites/{suite}/report` | `/report/{namespace}/{suite}` |
| `/componentstatuses` | `/componentstatuses` |
| `/moots` | the Moot list: a `MootList` of the Moots whose namespace the caller may `get crews` in (a SubjectAccessReview for each namespace, as the caller) |

Install values: `reportsAPI.tls.certManager.enabled` (default true) has cert-manager issue the serving certificate and put its CA in the APIService; when false the chart makes a self-signed certificate and keeps it across upgrades (delete the Secret to make a new one). The chart also adds a Role in `kube-system` that lets the operator read the one ConfigMap `extension-apiserver-authentication`, and the ClusterRole that lets callers through the API server's own check (see [who is asking](../../concepts/who-is-asking/#any-kubeconfig-through-the-api-server)). It is off by default because an APIService that is unavailable makes API discovery slow and noisy for every client of the cluster, it needs a certificate, it adds a Role in `kube-system`, and some managed control planes do not allow aggregated APIs. Every replica serves it, leader or not. The operator reads the API server's front-proxy CA from the `extension-apiserver-authentication` ConfigMap; a cluster whose ConfigMap has no `requestheader-client-ca-file` (some managed control planes) gets 503 from this API and the log says why, and the report service stays the path. The API server's request timeout applies to a large export streamed through it; the report service stays the path when an export outlasts it.

## HTTP API

The SvelteKit server exposes the JSON and event-stream endpoints the pages use. Every one is a GET except sign-in, sign-out, asking a crew and acting on a conversation (stop, pause, resume and delete); any other method answers 405 with `Allow: GET, HEAD, OPTIONS`. Without a session they answer 401 (the sign-in page for pages), unless anonymous read-only viewing is on, which serves reads only. A Kubernetes call the signed-in person's RBAC refuses answers 403 with a plain message. List endpoints accept a `namespace` query parameter; an empty value lists across all namespaces.

| Endpoint | Method | Purpose |
|----------|--------|---------|
| `/signin`, `/signout` | POST | Sign in with a pasted token (form field `token`); sign out. Same-origin only |
| `/api/gateway/<namespace>/<crew>/ask` | POST | Ask the crew as the signed-in person: `{message, conversationId?, timeZone?, localDateTime?}`; answers `{conversationId, requestedAt, requestId}` or the gateway's refusal with its status |
| `/api/gateway/<namespace>/<crew>/conversations` | GET | The conversations the door lists for the signed-in person, each with its first question (the same list `kubectl kmoot conversation list` shows). With `all=true` and a `Kubemoot-Access-Reason` header, every caller's, each with its owner's id: the door allows it only to a person who holds `list` on `crews/conversations`, and records the reason |
| `/api/gateway/<namespace>/<crew>/<conversationId>/turns` | GET | The turns of one conversation, each with its question and, once ended, its answer, read through the door as the signed-in person (the turn's state, then its stream). Passes a `Kubemoot-Access-Reason` header on for another caller's conversation |
| `/api/gateway/<namespace>/<crew>/<conversationId>/stream` | GET | The answer as server-sent events, relayed from the gateway; refused for a conversation that is not theirs |
| `/api/kubemoot/operator` | GET | The operator's Deployment, uptime, leader and the Kubemoot CRDs, each read as the caller and each saying why it is missing when it is; always 200 |
| `/api/health`, `/api/version` | GET | Health check (open, no session needed); dashboard version |
| `/api/namespaces` | GET | The crews and the Moots the signed-in person may read: `{crews, moots, listsAcrossNamespaces}`, each Moot entry a `name`, its `namespace` and `canListAll` (the person holds `list` on `crews/conversations` there). Each namespace is read with the person's own token |
| `/api/moots` | GET | The Moots of the readable namespaces for the Moot page, from the reports API Moot list: door address, crews and the Ready, Authentication, Bus and Store conditions; a Moot the person may not read is a row that says so |
| `/api/nodes` | GET | Kubernetes nodes with accelerator information |
| `/api/nodes/<name>` | GET | One node with its CPU and memory use (metrics.k8s.io) and the pods on it, as you; use and pods each say why they are missing when the cluster does not serve them or you may not read them |
| `/api/node-usage` | GET | CPU and memory use per node, the pod count per node and the pods that hold accelerator devices, as you, with the same reasons |
| `/api/accelerator-use` | GET | Accelerator busy and memory per node from the `metrics.prometheusUrl` source: `{configured: false}` when none is set, else the reading or why it failed. Read with the dashboard's own access, node-level accelerator measures only, filtered to the nodes you can list |
| `/api/kubemoot/<plural>` and `/api/kubemoot/<plural>/<name>` | GET | List and detail for `agents`, `crews`, `models`, `modelservers`, `embeddingmodels`, `mcpservers`, `mcpgateways`, `mcpqualitypolicies`, `mcpcatalogs`, `mcpserverreports`, `ragsources`, `promptmodules`, `crewfitnesses`, `skills`, `recruitments`, `crewarchetypes`, `mootarchetypes`, `crewschedulingpolicies`, `notificationsinks`, `busaccesses` |
| `/api/kubemoot/config`, `/api/kubemoot/system-info`, `/api/kubemoot/topology` | GET | Configuration, system information, agent topology graph |
| `/api/kubemoot/crewfitnesssuites` | GET | Fitness suites; `<namespace>/<name>` is one suite; sub-paths under it serve `scores`, `iterations`, `transcript`, and `artifact` |
| `/api/kubemoot/crew-memory?crew=&namespace=` | GET | Crew memory facts |
| `/api/kubemoot/crew-memory/export?namespace=&crew=[&scope=moot]` | GET | The crew's memory (or, with `scope=moot`, the Moot's, through that crew) as an OMPI v0.6 zip, always screened (an `allowUnscreened` parameter is refused); `report=true` returns the selection report as JSON (left-out entries by key or opaque id and reason, never text) |
| `/api/kubemoot/conversation-export?namespace=&crew=&id=` | GET | One conversation as a zip, or a zip of zips with a manifest when `id` is repeated (at most 50); `report=true` returns the manifest as JSON; `timeZone` sets the zone of the times. The operator names the file |
| `/api/kubemoot/watch/<plural>` | GET | Kubernetes resource updates as server-sent events |
| `/api/nats/subscribe?subject=` | GET | Server-sent events for a NATS subject |
| `/api/nats/history`, `/api/nats/kv`, `/api/nats/stream`, `/api/nats/crews` | GET | Answer 501: the observer holds no stored data, so stored history, key-value views and replays are read through the namespace's door as you (the gateway routes above, crew memory and fitness) |
| `/api/nats/status` | GET | The NATS tile and page: server and account, as the observer can read them |
| `/api/nats/config` | GET | NATS connection status |

The browser talks to the SvelteKit server with server-sent events. Only the server holds a NATS connection (the `nats` client over TCP), so the browser never connects to NATS directly, and the server only reads from it. That connection is the dashboard's own, not yours (see [What runs as you](#what-runs-as-you)).

## Related

- [Observability](../observability/)
- [MCPServer guide](../../reference/mcpserver-guide/)
- [RAGSource guide](../../reference/ragsource-guide/)
- [Agent reference](../../reference/agent/)

A link from one page to the other opens its target and keeps it open: a thread or conversation older than the loaded history is read directly, and one the current filter would hide is shown anyway under the note **Outside the current filter**, with a **Show all** link that clears the filter. The filter itself is never changed for you. The open thread stays in the Discussions address (`?thread=`) so a reload keeps it.

## Signing in with your identity provider

People who have no Kubernetes account of their own can sign in with the identity provider your organization already uses (any OpenID Connect provider). An adopted project, [oauth2-proxy](https://oauth2-proxy.github.io/oauth2-proxy/), does the sign-in in front of the dashboard and hands the dashboard the person's ID token; Kubemoot adds no sign-in code of its own. It is off by default and renders nothing until you turn it on.

**The API server must trust the same issuer.** The dashboard makes every Kubernetes call with the person's own token, so the cluster itself has to accept the ID token: start the API server with `--oidc-issuer-url` (the same issuer as below), `--oidc-client-id` (the same client id) and the claim flags you use (`--oidc-username-claim`, `--oidc-groups-claim`, and `--oidc-username-prefix` if you want one). On a managed cluster that is the provider's own OIDC setting; on Talos it is the machine configuration's API server arguments. Without it every sign-in is refused, because the TokenReview that checks the token answers that it is not authenticated. What a person then sees is decided by RBAC for their OIDC user and groups, exactly as for a Kubernetes user: bind the roles you want to them, for example `kubemoot-viewer`.

1. Register a client for the dashboard at your provider, with the redirect URL `https://<public host><path prefix>/oauth2/callback` (for the default route, `https://kubemoot.example.com/dashboard/oauth2/callback`).
2. Create the Secret yourself, in the dashboard's namespace. The chart never creates it and never holds a value:

   ```bash
   kubectl create secret generic dashboard-oidc -n <namespace> \
     --from-literal=client-secret='<the provider client secret>' \
     --from-literal=cookie-secret="$(openssl rand -base64 32 | tr -- '+/' '-_')"
   ```

3. Turn it on (under `dashboard:` in the operator chart), together with the gateway route and the public origin:

   ```yaml
   auth:
     origin: https://kubemoot.example.com
     oidc:
       enabled: true
       issuerUrl: https://idp.example.com/realms/main
       clientId: kubemoot-dashboard
       redirectUrl: https://kubemoot.example.com/dashboard/oauth2/callback
       existingSecret: dashboard-oidc
   gateway:
     enabled: true
   ```

What the chart then renders: an oauth2-proxy Deployment (its image pinned by digest, no service account token mounted), its Service, and a headless Service whose addresses are the proxy's pods. The HTTPRoute (or Ingress) sends people to the proxy, and the proxy sends signed-in requests on to the dashboard Service with the ID token as `Authorization: Bearer`. A NetworkPolicy lets only the proxy's pods reach the dashboard port, so the proxy is the only way in; a plain `kubectl port-forward` to the dashboard pod still works for an administrator, because the kubelet's path is not subject to it on most network plugins (check yours).

The dashboard accepts that header only when `auth.trustedProxy` is on (`auth.oidc.enabled` turns it on) and only from the proxy's addresses; from any other address, or when it is off, the header is ignored and a person signs in as before. It checks the token with the same TokenReview as a pasted one, then opens the usual in-memory session, which ends when the token does. A token the API server refuses, or one that has expired, opens nothing. Signing out of the dashboard does not sign the person out of the provider; their next request signs them in again from the proxy, so sign out at `<path prefix>/oauth2/sign_out`.

To put your own proxy in front instead, set `auth.trustedProxy.enabled: true` and list its addresses in `auth.trustedProxy.addresses`, and restrict who can reach the dashboard port with your own NetworkPolicy.

The ID token's lifetime bounds the session, and the token is checked once when the session opens: if the provider revokes a person, their dashboard session keeps working until the token expires, though the API server still decides every call with RBAC. Ask your provider for a short token lifetime; keep the proxy's session cookie `Secure` (the default).
