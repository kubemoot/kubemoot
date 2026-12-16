---
title: "MootArchetype CRD"
weight: 9
description: "The MootArchetype resource: the declared phases, signal kinds, and state machine of a consensus archetype, and the review, ratify, signal and recheck settings the agent runtime reads. A v1alpha1 API."
---

## Overview

A `MootArchetype` declares the shape of a consensus archetype: the phases it passes
through, the kinds of signal agents may record, and the legal transitions between phases. The
operator installs one, `consent-3`, and validates the resource and the scheduling
policies that reference it.

> **Maturity.** `MootArchetype` is a newer feature and is not fully vetted. The API is
> `kubemoot.ai/v1alpha1`: expect the fields to change. Read
> [What it does today](#what-it-does-today) and
> [What it does not do yet](#what-it-does-not-do-yet) before building on it.

A `MootArchetype` is cluster-scoped (short name `mootarch`), so one archetype can be
referenced by `CrewSchedulingPolicy` resources in any namespace. The concept behind it
is described in [Consensus Model](../../concepts/consensus-model/#consensus-archetypes).

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MootArchetype
metadata:
  name: consent-3
spec:
  description: "Sociocracy 3.0 consent decision-making."
  phases:
    - name: triaging
      role: gatekeeping
      description: "Coordinator probes which agents should join the thread."
    - name: evaluating
      role: deliberation
      description: "Agents emit agree, concern, stand_aside, or block signals."
    - name: synthesis
      role: closure
      description: "Coordinator synthesizes the deliberation into a response."
  signals:
    - name: agree
      meaning: "Your finding stands."
    - name: concern
      meaning: "A finding on the table is wrong or unverified. Name in to the agent whose claim you doubt."
      addressed: true
      startsRecheck: true
    - name: question
      meaning: "Ask the agent that made a finding to recheck it."
      terminal: false
      addressed: true
  recheck:
    maxRounds: 1
  stateMachine:
    initial: triaging
    transitions:
      - from: triaging
        to: evaluating
        "on": all-triaged
      - from: evaluating
        to: synthesis
        "on": settled
```

## Spec

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `description` | string | no | Human-readable explanation of the archetype. |
| `phases` | list of phase | yes (at least one) | The phase definitions. See [Phases](#phases). |
| `signals` | list of signal | no | The kinds of verdict an agent records with the signal tool. See [Signals](#signals). When absent, agents record their verdict the way they did before the tool existed. |
| `recheck` | object | no | The clarifying-question round. See [Recheck](#recheck). When absent, a thread may have one question. |
| `stateMachine` | object | no | The legal phase transitions. See [State machine](#state-machine). When absent, progression is sequential in the order the phases are declared. |
| `review` | object | no | Which analysts the coordinator convenes for review. See [Review](#review). When absent, every analyst reviews. |
| `recruit` | object | no | Whether an agent may ask the crew to recruit a specialist during a discussion: `when` (`never`, the default, or `gap`), `signal` (the declared signal that asks; required for `gap`), `scope` (`agent`, the default, or `crew`) and `maxPerDiscussion` (0 to 4, default 1). It only declares the request: a recruit forms only when the Moot allows formation ([Moot](../moot/#pool-limits-and-the-budget)). The operator hands the block to the coordinator as `KUBEMOOT_DISCUSS_RECRUIT_WHEN`, `_SCOPE`, `_SIGNAL` and `_MAX_PER_DISCUSSION`; a coordinator with no block, or one it cannot read, never asks. The coordinator counts its own requests per thread as advice and the operator counts again. A request goes out on `kubemoot.recruit.<namespace>.<crew>.q` and is answered on the lifecycle subject ([Recruitment](../recruitment/)). |
| `ratify` | object | no | Whether the contributors ratify the coordinator's draft before it is released, and how. See [Ratify](#ratify). Ratification is opt-in and experimental: when absent, they do not. |

### Phases

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | yes | The phase name. `CrewSchedulingPolicy` rules reference it. |
| `role` | string | no | What the phase accomplishes, such as `gatekeeping`, `deliberation`, or `closure`. Informational. |
| `description` | string | no | A one-line explanation shown in dashboards. |

### Review

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `convene` | `all` or `domain` | `all` | `all`: the analysts the coordinator itself selected, or every analyst when it selected none (the behavior before review was declared). `domain`: only the analysts whose declared [`domains`](../agent/#specdomains) touch the question or the data the toolers gathered. |
| `fallback` | `primary` or `all` | `primary` | Applies when `convene` is `domain` and no analyst matches. `primary`: the one analyst that best matches the question's words and the gathering toolers' domains. `all`: every analyst. |
| `generalists` | `always` or `selected` | `always` | Applies when `convene` is `domain`. `always`: an analyst that declares no `domains` (a generalist, such as the arithmetic analyst) reviews every discussion. `selected`: a generalist reviews only the discussions where the coordinator selected it for the question, so a question that needs no computation does not wait on it. |
| `order` | `together` or `generalistsFirst` | `together` | `together`: every convened analyst reviews at once. `generalistsFirst`: the convened generalists review first; the convened analysts that declare `domains` review after every generalist has replied, and see the generalists' findings, with their `[CALL ...]` lines, as they see the toolers'. See [Review order](#review-order). |

With `generalists: always` (the default), an analyst that declares no `domains` is a generalist and
reviews every discussion in `domain` mode, except one that declares `work: calculate`: a calculator
reviews when the coordinator selected it or when the findings contain a calculation to check. When
`domain` matches nothing and nothing ranks the analysts either (no analyst declares a domain the
question or the data touches), no analyst is relevant, provided at least one analyst declares a domain so that
relevance can be judged; a crew whose analysts declare none keeps every analyst reviewing. If every finding agrees, the discussion goes
from evaluation straight to the answer, and the answer says no reviewer checked it; a concern, a block or a failure
convenes every analyst instead. A question in an analyst's domain is never finished without that
analyst. See [Who reviews](../../architecture/tooler-analyst-architecture/#who-reviews) for how the match works.

```yaml
spec:
  review:
    convene: domain
    fallback: primary
    generalists: always
    order: generalistsFirst
```

The operator reads the block of the crew's archetype (the `archetypeRef` of the
`CrewSchedulingPolicy` naming the crew, `consent-3` without one) and gives it to the crew's
coordinator as `KUBEMOOT_DISCUSS_REVIEW_CONVENE`, `KUBEMOOT_DISCUSS_REVIEW_FALLBACK`, `KUBEMOOT_DISCUSS_REVIEW_GENERALISTS`, `KUBEMOOT_DISCUSS_REVIEW_ORDER` and `KUBEMOOT_DISCUSS_REVIEW_WHEN`. A coordinator that gets no `KUBEMOOT_DISCUSS_REVIEW_ORDER` (an older operator) reviews together. The
`consent-3` archetype the operator installs sets `convene: domain` and `order: generalistsFirst`. An edit to the block
re-reconciles the coordinators. An Agent's own `spec.deployment.env` wins over both.

The CRD gains the `review` field, so apply the new CRDs before the operator chart that sets it. Flux installs use `crds: CreateReplace` on the HelmRelease; plain `helm` installs apply the CRDs first (`kubectl apply -f` the chart's `crds/` directory), because `helm upgrade` does not update CRDs.

#### Review when

`review.when` says whether the review phase runs after the evaluation. It is a switch for measuring
what review buys: review is about two thirds of the time to an answer.

| Value | The review phase |
|---|---|
| `always` (the default; absent means `always`) | runs after every evaluation, as before |
| `disagreement` | runs only when the evaluation produced a concern, a block or a failure, or when at least two agents signalled different kinds of verdict (an agree and a declared kind such as `no_data`; a stand-aside is not a verdict, and a lone declared kind with no agree is one kind, not disagreement); otherwise it is skipped with the reason `no_disagreement` |
| `never` | is always skipped, with the reason `review_off` |

An infrastructure failure (every agent failed the same way) skips the review first, whatever `when` says.
A skipped review goes straight to synthesis, so the analysts never act: nothing they would have checked is
checked, and a thread that would have been corrected by a review is answered from the findings as they stand.
When the review runs, its rechecks and the concern gate (a concern wakes an agent only when it names the claim
it doubts and what contradicts it) apply as before.

The reason is in the thread's event log (the reason of the phase change to synthesizing), and the thread's
close carries `reviewSkipped` (`review_off` or `no_disagreement`; absent when `when` did not skip the review) next to `extraRounds`, so a measurement can count how
often the review ran. The CRD accepts only the three values, and has no default: an archetype that sets none sets no variable. A coordinator that gets another value (an older
CRD, or an env set by hand) logs a warning and reviews always. The operator chart's
`archetypes.consent3.review.when` value sets it on the shipped `consent-3` archetype, which ships with `never`:
on the reference crew's fitness scenarios the review did not change how many answers passed and tripled the
time to an answer. Set `always` or `disagreement` to turn it on, or an empty value to leave it unset (`always`).

#### Review order

A generalist (an analyst that declares no `domains`, such as one that computes over stored results)
and a domain analyst (one that checks findings in its domains) are different reviewers. A domain
analyst checks a number best when it can read the working behind it, and that working does not
exist until the generalist has run. With `order: generalistsFirst` the review runs in two passes:

1. The coordinator wakes the convened generalists alone.
2. When every one of them has published a terminal signal (`agree`, `concern`, `stand_aside`,
   `block`, `failure`), or its deadline has expired and counted as a `failure`, the coordinator wakes
   the convened domain analysts. What it shows them includes the generalists' findings, with their
   `[CALL ...]` lines, laid out as the toolers' findings are, so the stored working of each call
   (under `<result key>.call`) can be read. A finding's `[CALL ...]` lines are kept when a long finding is cut,
   and a generalist's `stand_aside`, `block` or `failure` is shown too. A coordinator that restarts
   mid-review picks the passes up again from the roster it restored.
3. The clarifying-question round (`recheck`) runs as before, inside either pass, and holds the
   pass until the question is answered.

A generalist that fails or misses its deadline does not hold the second pass back. When the
convened analysts are all generalists or all domain analysts, there is one pass, as with `together`.

### Ratify

After the coordinator drafts the answer, the agents that contributed check it against what they found
(see [Ratification](../../concepts/consensus-model/#ratification)). The block declares how.

Ratification is **off by default** and experimental: it adds time to every answer and can agree without checking (see
[Limits](../../concepts/consensus-model/#limits)). A crew opts in with
`enabled: true`.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | `true` turns ratification on. `false`, or omitting it, releases the draft as the answer, with no ratification (`SYNTHESIZING` goes straight to `CLOSED`). |
| `maxRounds` | int, 1 to 5 | `2` | Most rounds the draft is put to the table: round 1 is the draft, each further round a revision on the objections. At `2` the coordinator revises once. At `1` it never revises: an objection is released with the answer. |
| `roster` | `contributors` or `crew` | `contributors` | Who ratifies. `contributors`: every Tooler with a terminal `agree`, `concern` or `block` in the turn, and every Analyst that reviewed. `crew`: also every other Tooler and Analyst of the crew that has resumes. |

```yaml
spec:
  ratify:
    enabled: true
    maxRounds: 2
    roster: contributors
```

The operator reads the block of the crew's archetype (the same lookup as `review`) and gives it to the
crew's coordinator as `KUBEMOOT_DISCUSS_RATIFY_ENABLED`, `KUBEMOOT_DISCUSS_RATIFY_MAX_ROUNDS` and
`KUBEMOOT_DISCUSS_RATIFY_ROSTER`. An absent block, or a block without `enabled`, sets
`KUBEMOOT_DISCUSS_RATIFY_ENABLED=false`, and a coordinator that is given no value leaves ratification off. An Agent's own `spec.deployment.env` wins over both. An edit to the block re-reconciles
the coordinators.

The shipped `consent-3` archetype sets `ratify.enabled: false`. The separate
`consent-3-unratified` archetype is **deprecated** and is removed in the next release: it differs
from `consent-3` only by this setting, which is now the default. Change an `archetypeRef` that
names it to `consent-3`.

The field is optional and additive: a crew whose archetype has no `ratify` block works as it did
before ratification existed. Apply the new CRDs before the operator chart that sets the block (see
[Review](#review)).

### Signals

Each entry declares one kind of verdict. The runtime offers every agent of a crew on the
archetype one tool, `signal`, built from this list: its `kind` parameter takes the declared
names, and its description lists each name with its meaning. An agent records its verdict by
calling the tool; its reply text stays its finding. See
[How an agent records its verdict](../../concepts/signals-and-protocol/#how-an-agent-records-its-verdict).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `name` | string | required | The kind, as the agent passes it: lower case letters, digits and underscores, at most 32 characters. Unique in the list. |
| `meaning` | string | required | What the kind says, in plain words, at most 300 characters. The model reads it to choose a kind. |
| `terminal` | bool | `true` | Whether the kind ends the agent's turn in the phase, so the phase can settle on it. A question is not terminal: the asker's turn stays open until it signals again. |
| `addressed` | bool | `false` | Whether the kind is said to one named agent. The tool then requires `to`, the agent's name; for a `concern` `to` is optional, and a concern naming no agent is a note on the table. |
| `startsRecheck` | bool | `false` | Whether the kind, said to a named agent, starts that agent's recheck: the agent is asked to run its assessment again and answer, and the agent that said the kind signals again. It runs within [`recheck.maxRounds`](#recheck); a kind that names no agent or an unknown one, or with no round left, stays a note on the table. Ignored on a kind that is not addressed. Unset keeps today's behavior: only a `question` starts a recheck. |

The runtime knows what these names do in a phase:

| Name | Published as | What the coordinator does |
|------|--------------|---------------------------|
| `agree` | `agree` | Counts the finding as standing. |
| `concern` | `concern`, or `question` when it names an agent and the kind has `startsRecheck` | Weighs the objection; the phase does not take the early settle while it stands. A concern that starts a recheck is relayed like a question and settles as the asker's verdict after the answer. |
| `question` | `question` | Starts the [clarifying-question round](../../concepts/consensus-model/#clarifying-questions). |
| `stand_aside` | `stand_aside` | Counts the agent as having nothing to add. |
| `tool_gap` | `concern` whose content is the missing tool | Weighs it as a concern and feeds gap detection. |
| `no_data` | `failure` with `failureType: gather_failed` | Counts a failed gather, never an agreement. |
| `block` | `block` | Records a strong objection. |

An archetype may declare other names. The runtime publishes such a kind as a `signal` message
with the name in `metadata.signalKind`, ends the agent's turn when the kind is terminal, and
shows it to the synthesis. It has no other phase logic for it.

The operator gives the declared kinds to every agent of the crew as
`KUBEMOOT_DISCUSS_SIGNALS`, a JSON list. An edit to the list re-reconciles the crew's agents.
An archetype stored before kinds were declared, whose `signals` is a list of bare names, still
decodes; a bare name has no meaning, so it is not offered to a model, and an archetype with only
bare names offers no tool.

```yaml
spec:
  signals:
    - name: agree
      meaning: "Your finding stands: it answers your part of the question from what your tools returned."
    - name: question
      meaning: "You doubt a finding and want the agent that made it to recheck."
      terminal: false
      addressed: true
```

### Recheck

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `maxRounds` | int, 0 to 5 | `1` | Most clarifying questions the coordinator relays per thread, whether started by a `question` or by a concern that starts a recheck. `0` turns the round off: either is then recorded as the asker's concern. |

The operator gives the value to the crew's coordinator as `KUBEMOOT_DISCUSS_RECHECK_MAX_ROUNDS`.

```yaml
spec:
  recheck:
    maxRounds: 1
```

The `consent-3` archetype the operator installs declares the seven kinds in the table above and
`recheck.maxRounds: 1`. Apply the new CRDs before the operator chart that sets them (see
[Review](#review)).

### State machine

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `initial` | string | yes | The name of the starting phase. |
| `transitions` | list of transition | yes (at least one) | The legal edges. |

Each transition has:

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `from` | string | yes | The phase the edge leaves. |
| `to` | string | yes | The phase the edge enters. |
| `on` | string | no | The trigger condition, such as `all-triaged` or `settled`. Informational. |

Quote `"on"` as a YAML key so it is not read as a boolean.

## Status

| Field | Description |
|-------|-------------|
| `valid` | `true` when the spec validates. |
| `message` | The result: a summary when valid, the first violation when not. |
| `conditions` | Standard Kubernetes conditions. |

`kubectl get mootarchetypes` (or `kubectl get mootarch`) lists each archetype with its
phase names and validity.

## What it does today

- **The runtime reads `review`, `ratify`, `signals` and `recheck`.** The signal kinds become
  each agent's signal tool, and `recheck` sets how many clarifying questions a thread may have.
- **The operator validates state-machine edges.** `stateMachine.initial` and every
  transition `from` and `to` must name a declared phase. A violation sets
  `status.valid` to `false` and reports the first offending name in `status.message`.
- **`CrewSchedulingPolicy` validates its phase names against it.** Each rule in a
  [`CrewSchedulingPolicy`](../../architecture/scheduler/) names a phase so the scheduler can choose a model
  for that phase. The policy's `archetypeRef` (default `consent-3`) selects the
  archetype, and every `rules[].phase` must be one of its declared phase names. A name
  that is not declared is reported in the policy's `status.validationError`. When the
  referenced archetype is not installed, the policy is accepted and the error notes
  that validation is waiting for the archetype.

## What it does not do yet

- **The runtime does not read the phases or the state machine.** Editing them does not change
  how a discussion runs. Editing `review`, `ratify`, `signals` or `recheck` does.
- **The discussion's phases and transitions are fixed in code.** The runtime moves a
  discussion through its own sequence: advisory, evaluating, review, synthesis, and ratify.
  That sequence does not come from the archetype.
- **The declared phases are scheduling phases.** The phases `consent-3` declares
  (`triaging`, `mulling`, `triage`, `evaluating`, `synthesis`) are the names a
  `CrewSchedulingPolicy` uses to choose a model per phase. They do not name the
  runtime's advisory, evaluating, review, synthesis, and ratify sequence, and there is no
  mapping between the two.
- **`role` and `on` are informational.** The operator does not interpret them.
- **A declared kind outside the runtime's table has no phase logic.** It is recorded, settles
  the agent's turn when terminal, and is shown to the synthesis; nothing else.
- **Adding an archetype does not add a behavior.** Applying a new `MootArchetype`
  extends the set of phase names a scheduling policy may use. It does not add a new way
  for a crew to deliberate.

## Direction

The aim is for an archetype to become the declared shape of a crew's deliberation:
its phases, who participates in each, and the decision points, with the decision
criteria governed by the crew's [ADL](../adl-reference/) and the runtime enforcing the
mechanics (timeouts, delivery, and the signal protocol). Changing how a crew
deliberates would then be a manifest edit, the way changing what an agent believes is
already a `PromptModule` edit. Consent, hierarchy, debate, and expert-panel patterns
are all valid archetypes under that model.

This is roadmap direction, not shipped behavior. See
[Consensus archetypes declared, not coded](../../introduction/roadmap/#consensus-archetypes-declared-not-coded)
on the roadmap and [Consensus Model](../../concepts/consensus-model/#consensus-archetypes)
for the concept.

## Related

- [Consensus Model](../../concepts/consensus-model/): the archetype concept.
- [Scheduler](../../architecture/scheduler/): how `CrewSchedulingPolicy` uses phases.
- [Models](../models/): model selection per phase.
