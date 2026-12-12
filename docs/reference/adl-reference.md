---
title: "ADL Reference"
weight: 10
description: "The complete ADL vocabulary: prompt keywords and fitness assertions."
---

ADL has two dialects that share a style. The **prompt** dialect composes an agent's
behavior; the **fitness** dialect specifies executable checks against a live crew. This
page is the complete vocabulary for both; see
[ADL, the Architecture Definition Language, for agents](../concepts/agent-definition-language.md)
for where the notation comes from and how Kubemoot applies it. For how to write and run
it, see [Write Agents & ADL](../user-guides/write-agents-and-adl.md) and
[Kubemoot Crew Fitness Functions](../fitness/kubemoot-crew-fitness-functions.md).

## Prompt ADL

Prompt ADL is stored in the `content` of a `PromptModule` CR. Modules are concatenated
by `order` to form an agent's system prompt.

| Keyword | Form | Meaning |
|---|---|---|
| `DESCRIPTION` | `DESCRIPTION <text>` | A one-line statement of the module's purpose. |
| `DEFINE DOMAIN` | `DEFINE DOMAIN <name>` | Open a top-level scope for a block of rules. |
| `DEFINE COMPONENT` | `DEFINE COMPONENT <name>` | Open a named sub-scope; give Tooler and Analyst models a scannable heading for a cluster of rules. |
| `WHEN ... THEN ...` | `WHEN <condition> THEN <action>` | A conditional rule, the core of ADL. The block form `WHEN <condition>:` followed by indented actions is equivalent. |
| `ALWAYS` | `ALWAYS <action>` | An unconditional positive rule. |
| `NEVER` | `NEVER <action>` | An unconditional prohibition. |
| `ASSERT` | `ASSERT <invariant>` | An invariant the agent must hold. |
| `FOREACH ... CONTAINED WITHIN ...` | `FOREACH <item> CONTAINED WITHIN <set>` | Iterate over a set within a boundary. |

Conditions may combine with `AND`. Write one behavior per line so each rule is a
reviewable, diffable unit.

```text
DESCRIPTION How this Tooler investigates and reports.

DEFINE COMPONENT investigation

WHEN question touches your domain AND you have tools:
  USE tools first, then report facts. Real data, even partial, beats a gap report.

ALWAYS report a tool failure as a failure signal, never as a silent stand-aside.
NEVER include internal directives in the user-facing answer.
ASSERT the brief is additive guidance only.
```

### Placeholders

A module can name the agent's own tools without hardcoding them. A shared module is
given to many agents with different tool sets, so a tool name written into it is wrong
for every agent that does not have that tool, and the agent is invited to call a tool
that does not exist.

| Placeholder | Replaced with |
|---|---|
| `${agent.tools}` | The names of the tools this agent registered from its gateway, sorted and separated by commas, or `none` when it has no tools. |

```text
ASSERT the tools you have are: ${agent.tools}. Call only these.
WHEN you need a list of objects THEN use your list tool from that set.
```

The agent runtime replaces the placeholder each time it builds the system prompt, from
the tool set it holds at that moment. A tool the gateway gains or loses after the agent
started shows up in the next prompt, with no restart. The list carries names only: each
tool already reaches the model with its description in the tool definitions of the same
request, so repeating descriptions would spend prompt budget on text the model has.

A module without the placeholder is unchanged. A runtime that predates the placeholder
leaves the text `${agent.tools}` in the prompt, so write the sentence around it to read
sensibly with the token in place and put the rule itself in terms of tool kinds.

### Memory directives

An agent may emit a `REMEMBER:` line to write a fact to its working memory (for example
`REMEMBER: gpu-topology | gpu-a | label exported_namespace="ollama-a"`). These
directives are internal: a `NEVER include internal directives in the user-facing answer`
rule keeps them out of responses.

`REMEMBER:` writes a fact about the cluster or the domain, which every turn of the crew recalls.
`REMEMBER_PERSON: <topic> | <key> | <value>` writes a fact about the person asking, which only that
person's turns recall. The runtime attaches the person from the turn's verified identity, so a model
chooses the scope of a fact and never whose memory it lands in. The crew keeps person facts only when
the installer opts in (`spec.memory.personScope`, see the [Crew reference](../crew/#three-scopes-the-moots-the-crews-and-a-persons));
otherwise the line is dropped.

## Fitness ADL

A fitness scenario pairs a question with inline gates and an optional deferred quality
judgment. Scenarios live in a crew's `fitness/` directory as `.adl` files; the runner
also accepts the same scenario as prose Markdown and auto-detects the form.

| Keyword | Form | Meaning |
|---|---|---|
| `DESCRIPTION` | `DESCRIPTION <text>` | What the scenario verifies. |
| `REQUIRES` | `REQUIRES <precondition>` | A precondition for the run, for example `deployed crew with discussion.enabled`. |
| `TESTS` | `TESTS <work>` | The kind of work the scenario tests: `gather`, `calculate`, `fact-check`, `answer` or `triage`. See [Model quality evidence](../crewfitnesssuite/#model-quality-evidence). |
| `PLANTED` | `PLANTED "<RE2 pattern>"` | With `TESTS fact-check`: the wrong claim the scenario plants in a worker's finding. In Markdown, `Planted: <pattern>`. See [Model quality evidence](../crewfitnesssuite/#model-quality-evidence). |
| `SETUP` | `SETUP`, then indented steps | The situation the scenario is judged against: Kubernetes manifests applied to a sandbox namespace, and the conditions to wait for. See [Setup](#setup-the-situation-a-scenario-is-judged-against). |
| `DEFINE CONST` | `DEFINE CONST <NAME> AS <value>` | A named constant. `QUESTION` is the prompt sent to the crew; `MAX_DURATION` seeds the wall-clock deadline, a reference limit that a [time scale](../crewfitnesssuite/#time-scale-the-same-scenarios-on-any-hardware) multiplies. |
| `ASSERT(...)` | `ASSERT(<gate>)` | An assertion the runner evaluates. Inline gates are checked during the run; `DEFER` gates are scored afterward. |
| `#` | `# <text>` | A comment. |

### Setup: the situation a scenario is judged against

A `SETUP` block gives a trial a situation to be judged against: a broken workload for a diagnosis crew, pending work for a scheduling crew. It is a Kubemoot capability of the fitness harness, so any crew's scenarios can use it. It applies Kubernetes objects only; a document in a store or a model is planted through that world's own interface. The shape follows the test steps of [Chainsaw](https://kyverno.github.io/chainsaw/): an apply operation, and a wait on a condition with a timeout, written as ADL so the scenario stays one file.

```text
SETUP
  STEP <name>
    APPLY
      <one or more YAML manifests, separated by ---, indented under APPLY>
    WAIT <Kind>/<name> FOR <Condition>=<True|False|Unknown> [TIMEOUT <duration>]
    WAIT <Kind> -l <selector> FOR <Condition>=<True|False|Unknown> [TIMEOUT <duration>]
```

The block ends at the first line that is not indented. Indent with spaces. Only ADL scenarios carry a `SETUP`.

| Part | Meaning |
|---|---|
| `STEP <name>` | Names a step (letters, digits, `-` and `_`; unique; at most 16). Its operations run in the order written, and steps run in the order written. |
| `APPLY` | Applies the manifests under it. The operator uses server-side apply, as `kubectl apply --server-side` does. An object that does not exist is created. An object an earlier step applied is changed: write the complete object the step wants, and what an earlier step set and this one leaves out is removed, so a later `APPLY` of the same kind and name is how a step changes what an earlier one built. At most 64 manifests of 64 KiB each in all. |
| `WAIT <Kind>/<name> FOR <Condition>=<Status>` | Ends when the object shows that status condition, for example `Available=True` on a Deployment or `Ready=False` on a Pod. |
| `WAIT <Kind> -l <selector> FOR ...` | Ends when at least one object matches the label selector and every match shows the condition. |
| `TIMEOUT <duration>` | The safety net of one wait, from `1s` to `30m`, `5m` by default. The wait ends on the state; the timeout only ends a wait whose state never comes. It is not scaled by the time scale. |
| `${SANDBOX}` | The name of the trial's sandbox namespace. It stands in the `QUESTION`, in a judge reference (`DEFER ... REFLECTS "..."`) and in a manifest. A scenario that uses it without a `SETUP` is refused. |

**Images.** Every container image in a fixture is written `name:tag@sha256:<64 hex digits>`, so the situation is the same on every run and every cluster. Look the digest up (for example `docker buildx imagetools inspect busybox:1.37`) and keep the tag for people to read. A fixture whose image has no digest is refused.

**What a fixture may be.** A fixture is a namespaced object of one of these kinds: `ConfigMap`, `CronJob`, `DaemonSet`, `Deployment`, `Job`, `Pod`, `Service`, `StatefulSet`, each under its usual apiVersion (`v1`, `apps/v1`, `batch/v1`). It has a `metadata.name`. It names no namespace, or `${SANDBOX}`. The parser refuses everything else before anything runs, and a scenario with a refused setup ends in phase `Error` with the reason: a cluster-scoped kind (a Namespace, Node, PersistentVolume, StorageClass, ClusterRole, a CRD), a manifest in another namespace, a kind outside the list (a Secret, a ServiceAccount, a Role or RoleBinding, any custom resource), a `generateName`, `metadata.finalizers` or `metadata.ownerReferences` (a fixture neither holds the sandbox's deletion back nor is owned by an object elsewhere), a wrong apiVersion, a container image of a pod spec (a Pod, or the pod template of a Deployment, StatefulSet, DaemonSet, Job or CronJob) that is not pinned by digest, an unknown wait target, a bad condition or timeout, and more than the limits above.

**Isolation.** The operator creates one namespace for each trial, named `fx-<CrewFitness name>-<hash>`, and applies fixtures only there. The namespace carries the labels `kubemoot.ai/fitness-sandbox=true`, `kubemoot.ai/fitness-trial=<CrewFitness name>`, `kubemoot.ai/fitness-trial-namespace=<its namespace>` and `kubemoot.ai/fitness-trial-uid`, and the managed-by value `kubemoot-fitness`, so neither a Moot's deletion nor a crew's label cleanup reaches it. It enforces the `baseline` Pod Security level (a fixture cannot be a privileged pod or mount the node), holds a quota of 20 Pods and 10 Services, and has a NetworkPolicy that admits only the sandbox's own pods in and lets its pods reach each other and DNS, so a fixture cannot call a service in another namespace. The operator holds no right to write fixtures. For each sandbox it makes a ServiceAccount `fitness-fixtures`, binds it in the sandbox only to the chart's ClusterRole `kubemoot-fitness-fixtures` (create, change and delete of the fixture kinds above, never a Secret, an access object or a namespace), asks for a ten-minute token for it, and applies the fixtures as that account. The operator needs only `bind` on that role, so a fixture kind can never be written outside a sandbox even by a defect in the operator. The fitness runner's ServiceAccount gets nothing for fixtures: it only learns the sandbox's name. The architecture rule `fitness-fixtures-stay-in-the-sandbox` keeps this in CI.

**Lifecycle.** See [Scenario setup](../crewfitnesssuite/#scenario-setup-a-situation-to-judge-against) for the order, the status and the failure cause.

**Reading the sandbox.** The operator gives the crew read access to the sandbox, in the sandbox only: it binds a ClusterRole to the ServiceAccounts the crew's Agents (`spec.deployment.serviceAccountName`) and MCP servers (`spec.serviceAccountName`) run as, and deletes the binding with the sandbox. The role is `spec.sandboxReadRole` of the CrewFitnessSuite and defaults to the built-in `view`. A diagnosis crew whose tools read more than `view` allows (events and pod logs are in `view`, Secrets are not) names a role of its own, which the cluster owner installs and lists in the operator chart's `fitness.sandboxReadRoles`. That one list gives the operator the right to bind those roles and tells it which names a suite may use (its `--fitness-sandbox-read-roles` flag). A suite that names another role, or one the cluster refuses to bind, fails the trial with the role and the allowed ones in `status.setup.message`. A crew that already reads cluster-wide is unaffected.

### Inline assertion patterns

`ASSERT(...)` recognizes a fixed set of inline patterns, evaluated deterministically by
the runner:

| Pattern | Checks |
|---|---|
| `POST to discussion endpoint returns 200 with conversationId` | The request succeeds and returns a conversation id. |
| `SSE stream emits "X" event` | A named Server-Sent Event is received. |
| `SSE stream emits "X" event within N seconds` | The event arrives before a deadline. |
| `discussion completes with "done" event within MAX_DURATION` | The run finishes before the deadline. |
| `at least N specialist(s) contribute with signal=agree` | Minimum specialist participation. |
| `0 specialists contribute with signal=agree` | No specialists engage (a stand-aside scenario). |
| `coordinator produces synthesis` | A synthesis is produced. |
| `synthesis is non-empty` | The synthesis has content. |
| `synthesis CONTAINS "term"` | The synthesis includes a term. |
| `synthesis does NOT CONTAIN "term"` | The synthesis excludes a term. |
| `synthesis MATCHES "<RE2 pattern>"` | The synthesis matches an RE2 pattern, ignoring case. |
| `synthesis does NOT MATCH "<RE2 pattern>"` | The synthesis does not match the pattern. |
| `a reviewer signals concern OR question OR block` | An agent whose work is `fact-check` sent one of the listed signals. |

A custom assertion that matches no known pattern and is not a `DEFER` is passed through
as advisory: recorded but flagged for manual review.

### Deferred, graded judgment

```text
ASSERT(DEFER synthesis REFLECTS "<reference answer>")
```

`DEFER` defers an assertion to a post-run, reference-grounded judge. `synthesis REFLECTS
"..."` asks a judge crew to score the synthesis 0.0 to 1.0 against the reference answer,
fabrication-aware, rather than matching a string. This is the most informative check: it
judges meaning, not keywords.

### A complete scenario

```text
DESCRIPTION List nodes with roles, capacity, and Ready condition; real identities, no invented nodes.

DEFINE CONST QUESTION AS "List the Kubernetes nodes with their roles, CPU and memory capacity,
  and current Ready condition."
DEFINE CONST MAX_DURATION AS 480 seconds

ASSERT(POST to discussion endpoint returns 200 with conversationId)
ASSERT(SSE stream emits "thread_found" event within 30 seconds)
ASSERT(discussion completes with "done" event within MAX_DURATION)
ASSERT(at least 1 specialist contributes with signal=agree)
ASSERT(synthesis is non-empty)
ASSERT(synthesis CONTAINS "node")

# Reference-grounded quality, scored 0.0-1.0 by the deferred judge.
ASSERT(DEFER synthesis REFLECTS "Lists the cluster's nodes with their roles, CPU/memory capacity,
  and Ready condition, discovered not assumed. Real node identities; no invented nodes.")
```

## Next

- [ADL, the Architecture Definition Language, for agents](../concepts/agent-definition-language.md) - what ADL is and why.
- [Write Agents & ADL](../user-guides/write-agents-and-adl.md) - authoring prompt
  modules and composing them.
- [Kubemoot Crew Fitness Functions](../fitness/kubemoot-crew-fitness-functions.md) - the
  fitness CRD, run model, and reporting.
