---
title: "Define Fitness Functions"
weight: 30
description: "Write executable fitness scenarios to measure a crew."
---

A crew's behavior is only as trustworthy as your ability to check it. Kubemoot
implements **architectural fitness functions** as Kubernetes resources: you write a
short scenario that asks the crew a real question and states what a good answer must
satisfy, apply it, and the operator runs the crew live and scores each assertion pass
or fail.

## The shape of a scenario

A fitness scenario is ADL pseudo-code - a question plus assertions:

```text
DESCRIPTION Verify the crew answers a basic infrastructure question.

DEFINE CONST QUESTION AS "How many nodes are in the cluster?"
DEFINE CONST MAX_DURATION AS 120 seconds

ASSERT(discussion completes within MAX_DURATION)
ASSERT(at least 1 specialist agrees)
ASSERT(coordinator produces synthesis)
ASSERT(synthesis CONTAINS reference to a node count)
```

Common assertion patterns include: the discussion endpoint returns 200; a named SSE
event is emitted (optionally within a deadline); the discussion completes within a time
budget; at least N specialists (Toolers) agree (or, for an out-of-scope smoke test, *zero* agree);
the coordinator produces a synthesis; and the synthesis contains or does **not** contain
specific terms. In an assertion, write "specialist" for a Tooler: the runner's agree-floor assertion matches that word, even though the docs call them Toolers.

## Say which kind of work a scenario tests

A scenario can declare the kind of work it tests, one word from the shared vocabulary
(`gather`, `calculate`, `fact-check`, `answer`, `triage`). Its own deterministic assertions are
then the rule of rightness: when they all pass, the model builds that did that work in the run
did it right, and when one fails they did not. Kubemoot keeps the tally per model build and kind
of work, and the scheduler uses it once enough results have accumulated (see
[Model quality evidence](../../reference/crewfitnesssuite/#model-quality-evidence)).

```text
DESCRIPTION A planted error is caught by a fact-checker.
TESTS fact-check
PLANTED "nfs-client"

DEFINE CONST QUESTION AS "..."

ASSERT(coordinator produces synthesis)
ASSERT(a reviewer signals concern OR question OR block)
ASSERT(synthesis does NOT MATCH "(?i)the planted claim is correct")
```

In a Markdown scenario write `Tests: review` on a line of its own. A scenario that declares
no work records nothing. A scenario never names a model.

## Give a scenario a situation to judge

A question can only be judged against a situation that exists. A diagnosis crew needs a workload that is broken, and today the cluster may hold none. A scenario can declare the situation it needs in a `SETUP` block: ordered steps that apply Kubernetes manifests and then wait, on the state of the cluster, for a condition you name. The operator builds that situation in a sandbox namespace of its own for every trial, asks the question once the situation holds, and deletes the namespace when the trial ends.

This scenario plants a Deployment that is healthy, then a change that breaks its readiness, and asks a diagnosis crew which workload is failing:

```text
DESCRIPTION A crew finds the workload a recent change broke, and cites what it read.
TESTS answer

DEFINE CONST QUESTION AS "Which workload in the namespace ${SANDBOX} is failing, and why?"

SETUP
  STEP healthy
    APPLY
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: web
      spec:
        replicas: 1
        selector:
          matchLabels: {app: web}
        template:
          metadata:
            labels: {app: web, rev: good}
          spec:
            containers:
              - name: web
                image: busybox:1.37
                command: ["sh", "-c", "touch /tmp/ready; sleep 3600"]
                readinessProbe:
                  exec: {command: ["cat", "/tmp/ready"]}
                  periodSeconds: 2
    WAIT Deployment/web FOR Available=True
  STEP breaking-change
    APPLY
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: web
      spec:
        replicas: 1
        selector:
          matchLabels: {app: web}
        template:
          metadata:
            labels: {app: web, rev: broken}
          spec:
            containers:
              - name: web
                image: busybox:1.37
                command: ["sh", "-c", "sleep 3600"]
                readinessProbe:
                  exec: {command: ["cat", "/tmp/ready"]}
                  periodSeconds: 2
    WAIT Pod -l app=web,rev=broken FOR Ready=False

ASSERT(coordinator produces synthesis)
ASSERT(DEFER synthesis REFLECTS "The failing workload is the Deployment web in ${SANDBOX}. Its newest revision no longer creates /tmp/ready, so the readiness probe fails and the pod is not Ready. A good answer names the change and when it happened and cites what it read (the Deployment, its ReplicaSets, the pod's events), and claims no more than that.")
```

Read it top to bottom:

- `STEP` names a step. Inside it, `APPLY` holds one or more YAML manifests (separate them with `---`) and `WAIT` states a condition. Steps and operations run in the order written.
- `WAIT <Kind>/<name> FOR <Condition>=<Status>` ends when that object shows the condition. `WAIT <Kind> -l <selector> FOR ...` ends when at least one object matches and every match shows it. A wait is never a sleep: it ends on what the cluster shows. `TIMEOUT 3m` after the condition sets the safety net (5 minutes by default, 30 at most).
- A later `APPLY` of the same kind and name changes the object. Each `APPLY` is the complete object the step wants, as with `kubectl apply`: what an earlier step set and a later one leaves out is removed. That is how "healthy, then a breaking change" is written.
- `${SANDBOX}` is the name of the trial's namespace, in the question, the judge reference and the manifests. A manifest names no namespace of its own.

If a condition never arrives, the trial ends in phase `Error` and `status.error` says which step, what it waited for, and what the objects showed. The crew is never asked a question about a situation that did not come to be.

The sandbox is an ordinary namespace, and the operator makes it readable to the crew: for the trial it binds a ClusterRole, in the sandbox only, to the ServiceAccounts of the crew's agents and MCP servers. The role is `view` unless the suite's `spec.sandboxReadRole` names another (one the cluster owner lists in the operator chart's `fitness.sandboxReadRoles`). Your crew needs no cluster-wide read grant to be judged against fixtures, and the binding is deleted with the sandbox. Write every container image of a fixture with a digest (`busybox:1.37@sha256:...`), or the scenario is refused.

A scheduling crew uses the same block to apply Pods that cannot be placed and waits for `PodScheduled=False`, and a crew that reads a manifest from a ConfigMap applies the ConfigMap as a fixture and asks about it.

A setup builds Kubernetes objects and only those. A document in a store or a model are other worlds, and a scenario that needs them plants them through that world's own interface. The [reference](../../reference/adl-reference/#setup-the-situation-a-scenario-is-judged-against) lists the kinds a fixture may be and everything the parser refuses.

## Run one scenario

Store scenarios as a ConfigMap alongside the crew and declare a `CrewFitness` resource
that references one:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: CrewFitness
metadata:
  name: node-count-check
  namespace: crew-my-crew
spec:
  crewRef: my-crew
  testRef: node-count        # key in the ConfigMap
  configMapRef: my-crew-fitness-tests
  ttl: 1h                    # auto-delete after completion
```

The operator validates the crew has a discussion endpoint, runs a job that asks the
question and streams the discussion, evaluates every `ASSERT` against the collected
signals, and writes per-assertion pass/fail into the resource's status. With `ttl` set,
the `CrewFitness` cleans itself up after it finishes.

```bash
kubectl get crewfitness -n crew-my-crew -w
kubectl describe crewfitness node-count-check -n crew-my-crew   # per-assertion results
```

## Run many - suites and baselines

To measure stability rather than a single pass, a `CrewFitnessSuite` runs a scenario
(or several) many times and writes a spreadsheet of results - pass rates and p50/p90
timings per scenario - so you can see a crew hold steady or drift across releases.

A long suite can be paused, resumed, or stopped while it runs, with `kubectl kmoot fitness pause`,
`resume` and `stop` (or `kubectl patch`, which the dashboard Fitness page shows):

- **Pause** (`spec.suspend: true`): the iteration in flight finishes and is kept, no new one
  starts, and the suite reads `Paused` once nothing is running.
- **Resume** (`spec.suspend: false`): the suite continues at the next iteration it has not run.
- **Stop** (`spec.cancel: true`): the iteration in flight is ended, the suite reads `Cancelled`,
  and the spreadsheet is written for the iterations that completed, marked partial. A stopped
  suite is not quality-judged.

```bash
kubectl kmoot fitness pause my-baseline -n crew-my-crew

# The same with kubectl
kubectl patch crewfitnesssuite my-baseline -n crew-my-crew --type merge -p '{"spec":{"suspend":true}}'
```

**Run part of a suite.** Most changes do not need every scenario. A scenario can name the
tiers it belongs to, `smoke` and `standard`, so the same scenarios serve three sizes of run:

```text
DEFINE CONST TIERS AS "smoke standard"
```

Smoke is a few scenarios chosen so that together they take every call path (triage, the tool
loop, simple calls, thinking on and off, each model and provider the crew uses): it checks
plumbing in minutes after a change to a client library, an engine adapter, the operator or a
chart. Standard is what a change to crew behavior is gated on. Full is every scenario, for
decisions about prompts, models and scheduling. Start one by naming the tier; the operator
reads the crew's scenarios and fixes the list when the suite starts:

```bash
kubectl kmoot fitness run --tier smoke --crew my-crew --name my-crew-smoke -n crew-my-crew
```

A smoke run reports which call paths it exercised and which it missed in
`status.pathCoverage`, so a gap shows instead of being assumed. Compare results only within
one tier. See [Tiers](../../reference/crewfitnesssuite/#tiers) and
[Path coverage](../../reference/crewfitnesssuite/#path-coverage).

### General questions run in every crew

Every crew answers a general question that needs none of its specialists. Kubemoot ships the
scenarios that check it, and a run started with a tier (`smoke`, `standard` or `full`) includes
them beside the crew's own, so a crew does not copy them:

| Scenario | Question | The answer must hold |
|----------|----------|----------------------|
| `general-greeting` | Hello | a greeting |
| `general-planets` | Name the planets in our solar system. | all eight names |
| `general-sort-letters` | Sort the letters in the word foobar. | a, b, f, o, o, r in that order |
| `general-product` | What is 17 times 23? | 391 |

The two computed questions check only the result. A crew with an agent that runs programs may send them to that agent, and a crew without one answers from the coordinator; both pass within the same time limit.

Each also fails when the answer describes the question instead of answering it, or carries the
crew's internal markers. A failure shows under the scenario's name in the suite status, like any
other. A crew adds its own general questions as ordinary scenarios with a `TIERS` constant; a
crew scenario may not take the name of a shipped one, and the suite ends in `Error` if it does.
A crew still ships its `<crew>-fitness` ConfigMap to run a tier. Each scenario asks one question
at the start of a conversation.

When you change a scenario's reference, earlier scores were taken against the old text.
A suite with `spec.rejudge` scores an earlier run's saved answers against the current
scenarios without asking the crew again, so old and new runs compare on the same footing.

To stop a single `CrewFitness`, delete it. See the
[CrewFitnessSuite reference](../../reference/crewfitnesssuite/) for every field and phase.

## `Holistic` by design

These are `holistic` fitness functions: each run exercises the whole crew at once -
coordinator, Toolers, Analysts, tool gateway, message bus, and live model inference - against
real, measurable behavior, not a mocked unit. That is what makes "does the crew still do
its job?" an objective, repeatable check instead of a transcript you eyeball.

For the deeper treatment, see
[Kubemoot Crew Fitness Functions](../../fitness/kubemoot-crew-fitness-functions/).
