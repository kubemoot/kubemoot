---
title: "CrewArchetype CRD"
weight: 10
description: "The CrewArchetype resource: how a crew's agents work together: roles, phases, signal kinds, state machine, and the review, ratify, signal and recheck settings the agent runtime reads. A v1alpha1 API."
---

## Overview

A `CrewArchetype` coordinates the agents of a crew: the roles they take, the phases a discussion passes
through, the kinds of signal they record, and the legal transitions between phases. Its
behavior files (what each role is told) sit beside it as `PromptModule` resources; see
[Archetypes](../../concepts/archetypes/). The operator installs one, `panel`, and validates the
resource and the scheduling policies of the crews that name it.

> **Maturity.** The API is `kubemoot.ai/v1alpha1`: expect the fields to change. Read
> [What it does](#what-it-does) and [What it does not do](#what-it-does-not-do) before building on it.

A `CrewArchetype` is cluster-scoped (short name `crewarch`), so one archetype serves crews in any
namespace. A crew names it with [`Crew.spec.archetype`](../crew/#spec-fields); a crew that names none
runs on the install default (the chart value `archetypes.defaultCrew`, `panel`). The coordination of
crews with each other belongs to the [MootArchetype](../mootarchetype/). The concept behind the
discussion is described in [Consensus Model](../../concepts/consensus-model/#consensus-archetypes).

The chart renders the resource from the frontmatter of the archetype's `ARCHETYPE.md`:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: CrewArchetype
metadata:
  name: panel
spec:
  description: "A coordinator picks which specialists take the turn, each answers from its tools and signals agree, concern, question or block, a doubted finding is rechecked once, and the coordinator writes the one answer."
  roles:
    - name: coordinator
      description: "Opens the turn by choosing who takes it, settles it and writes the answer the person reads."
    - name: tooler
      description: "Gathers facts with its tools and reports what they returned."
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
| `roles` | list of role | no | The roles an agent may take through its [`discussRole`](../agent/#specdiscussrole): `name` and `description`. The role files of the archetype are matched to these names. See [Roles](#roles). |
| `phases` | list of phase | yes (at least one) | The phase definitions. See [Phases](#phases). |
| `signals` | list of signal | no | The kinds of verdict an agent records with the signal tool. See [Signals](#signals). When absent, agents offer no signal tool. |
| `recheck` | object | no | The clarifying-question round. See [Recheck](#recheck). When absent, a thread may have one question. |
| `secondBrief` | object | no | Whether the call that writes the answer may gather once more first. See [Second brief](#second-brief). When absent, it may not. |
| `stateMachine` | object | no | The legal phase transitions. See [State machine](#state-machine). When absent, progression is sequential in the order the phases are declared. |
| `scheduling` | object | no | The default scheduling policy of the crews on this archetype that name no policy in `spec.schedulingPolicyRef`: the same fields as a [`CrewSchedulingPolicy`](../../architecture/scheduler/#crewschedulingpolicy---the-affinity-class-crd) spec (`rules`, `qualityBias`, `topologySpread`, `placementPolicy`, `abilityWeight`, `qualityEvidence`), and no crew field. Each `rules[].phase` is one of this archetype's phases. See [Default scheduling](#default-scheduling). |
| `review` | object | no | Which analysts the coordinator convenes for review. See [Review](#review). When absent, every analyst reviews. |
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
| `convene` | `all` or `domain` | `all` | `all`: the analysts the coordinator itself selected, or every analyst when it selected none . `domain`: only the analysts whose declared [`domains`](../agent/#specdomains) touch the question or the data the toolers gathered. |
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

The operator reads the block of the crew's archetype (`Crew.spec.archetype`, the install default
without one) and gives it to the crew's
coordinator as `KUBEMOOT_DISCUSS_REVIEW_CONVENE`, `KUBEMOOT_DISCUSS_REVIEW_FALLBACK`, `KUBEMOOT_DISCUSS_REVIEW_GENERALISTS`, `KUBEMOOT_DISCUSS_REVIEW_ORDER` and `KUBEMOOT_DISCUSS_REVIEW_WHEN`. A coordinator that gets no `KUBEMOOT_DISCUSS_REVIEW_ORDER` reviews together. The
`panel` archetype the operator installs sets `convene: domain` and `order: generalistsFirst`. An edit to the block
re-reconciles the coordinators. An Agent's own `spec.deployment.env` wins over both.

Apply the chart's CRDs before the operator chart that sets a block. Flux installs use `upgrade.crds: CreateReplace` on the HelmRelease; plain `helm` installs apply them first (`helm show crds <chart> | kubectl apply --server-side -f -`), because `helm upgrade` does not update CRDs.

#### Review when

`review.when` says whether the review phase runs after the evaluation. It is a switch for measuring
what review buys: review is about two thirds of the time to an answer.

| Value | The review phase |
|---|---|
| `always` (the default; absent means `always`) | runs after every evaluation |
| `disagreement` | runs only when the evaluation produced a concern, a block or a failure, or when at least two agents signalled different kinds of verdict (an agree and a declared kind such as `no_data`; a stand-aside is not a verdict, and a lone declared kind with no agree is one kind, not disagreement); otherwise it is skipped with the reason `no_disagreement` |
| `never` | is always skipped, with the reason `review_off` |

An infrastructure failure (every agent failed the same way) skips the review first, whatever `when` says.
With `when: never` the coordinator is not offered the crew's analysts when it chooses who takes the turn, since they would have none. A skipped review goes straight to synthesis, so the analysts never act: nothing they would have checked is
checked, and a thread that would have been corrected by a review is answered from the findings as they stand.
When the review runs, its rechecks and the concern gate (a concern wakes an agent only when it names the claim
it doubts and what contradicts it) apply.

The reason is in the thread's event log (the reason of the phase change to synthesizing), and the thread's
close carries `reviewSkipped` (`review_off` or `no_disagreement`; absent when `when` did not skip the review) next to `extraRounds`, so a measurement can count how
often the review ran. The CRD accepts only the three values, and has no default: an archetype that sets none sets no variable. A coordinator that gets another value (an env set by hand) logs a warning and reviews always. The operator chart's
`archetypes.panel.review.when` value sets it on the shipped `panel` archetype, which ships with `never`:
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
3. The clarifying-question round (`recheck`) runs inside either pass, and holds the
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

The shipped `panel` archetype sets `ratify.enabled: false`.

The field is optional: an archetype with no `ratify` block leaves ratification off.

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
| `startsRecheck` | bool | `false` | Whether the kind, said to a named agent, starts that agent's recheck: the agent is asked to run its assessment again and answer, and the agent that said the kind signals again. It runs within [`recheck.maxRounds`](#recheck); a kind that names no agent or an unknown one, or with no round left, stays a note on the table. Ignored on a kind that is not addressed. Unset: only a `question` starts a recheck. |

The runtime knows what these names do in a phase:

| Name | Published as | What the coordinator does |
|------|--------------|---------------------------|
| `agree` | `agree` | Counts the finding as standing. |
| `concern` | `concern`, or `question` when it names an agent and the kind has `startsRecheck` | Weighs the objection; the phase does not take the early settle while it stands. A concern that starts a recheck is relayed like a question and settles as the asker's verdict after the answer. |
| `question` | `question` | Starts the [clarifying-question round](../../concepts/consensus-model/#clarifying-questions). |
| `stand_aside` | `stand_aside` | The question is not in the agent's lane, or what it examined holds nothing that bears on it. An agent whose evidence shows that the answer is none signals `agree`. |
| `tool_gap` | `concern` whose content is the missing tool | Weighs it as a concern and feeds gap detection. |
| `no_data` | `failure` with `failureType: gather_failed`, or `no_usable_data` when the runtime's record of the tool calls proves the sources answered | Counts a failure, never an agreement. |
| `block` | `block` | Records a strong objection. |

An archetype may declare other names. The runtime publishes such a kind as a `signal` message
with the name in `metadata.signalKind`, ends the agent's turn when the kind is terminal, and
shows it to the synthesis. It has no other phase logic for it.

The operator gives the declared kinds to every agent of the crew as
`KUBEMOOT_DISCUSS_SIGNALS`, a JSON list. An edit to the list re-reconciles the crew's agents.

```yaml
spec:
  signals:
    - name: agree
      meaning: "Your finding stands: it answers your part of the question, or some of it, from what your tools returned. Say what is missing when it answers only some."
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

The `panel` archetype the operator installs declares the seven kinds in the table above and
`recheck.maxRounds: 1`.

### Second brief

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `maxRounds` | int, 0 or 1 | `0` | Second briefs a question may have. With `1`, the synthesis call is offered the `brief_again` tool once; see [the second brief](../../concepts/consensus-model/#the-second-brief). |

The operator gives the value to the crew's coordinator as
`KUBEMOOT_DISCUSS_SECOND_BRIEF_MAX_ROUNDS`. The words of the tool and of the brief are in the
prompt file `second-brief.md`.

```yaml
spec:
  secondBrief:
    maxRounds: 1
```

The `panel` archetype the operator installs sets `secondBrief.maxRounds: 1`.

### Roles

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | yes | The role, as an Agent names it in `spec.discussRole`. Unique in the list. |
| `description` | string | no | What the role does, in one line. |

Behavior files under `roles/<role>/` of the archetype directory belong to the role and reach only agents
whose `discussRole` is that name. An agent whose `discussRole` the archetype does not declare gets the
condition `ArchetypeRole` `False` (reason `ArchetypeRoleUnknown`) and only the files that name no role.
The `panel` archetype declares `coordinator`, `tooler`, `analyst` and `researcher`.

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

### Default scheduling

`scheduling` is a policy spec without a crew: the rules every crew on the archetype follows unless it names its own
`CrewSchedulingPolicy`. The `panel` archetype ships the shared default, so a crew of the panel needs no policy of its own:

```yaml
scheduling:
  qualityBias:
    default: "0.5"
  rules:
    - phase: mulling
      require:
        matchLabels:
          capability/tool-calling: "true"
    - phase: triage
      preferFaster: 50
```

A crew resolves its policy in one order: the policy it names, else its archetype's `scheduling`, else the install
default (no per-phase rules; the realm's placement policy). A named policy replaces the archetype's block whole: the
two are not merged.

## Status

| Field | Description |
|-------|-------------|
| `valid` | `true` when the spec validates. |
| `message` | The result: a summary when valid, the first violation when not. |
| `files` | The behavior files the archetype resolved from its `PromptModule` resources: first the files that name no role, then each role with its files. |
| `conditions` | `SignalsDeclared` is `False` with reason `UndeclaredSignal` when a behavior file names a signal in its `signals` frontmatter that this archetype does not declare; the message names the file and the signal. |

`kubectl get crewarchetypes` (or `kubectl get crewarch`) lists each archetype with its phase names,
role names and validity. `kubectl kmoot archetype list` lists both archetype kinds.

## What it does

- **The runtime reads `review`, `ratify`, `signals`, `recheck` and `secondBrief`.** The signal kinds become
  each agent's signal tool, and `recheck` sets how many clarifying questions a thread may have.
- **The operator validates state-machine edges.** `stateMachine.initial` and every
  transition `from` and `to` must name a declared phase. A violation sets
  `status.valid` to `false` and reports the first offending name in `status.message`.
- **`CrewSchedulingPolicy` validates its phase names against it.** Each rule in a
  [`CrewSchedulingPolicy`](../../architecture/scheduler/) names a phase so the scheduler can choose a model
  for that phase. The policy names no archetype: each crew that names the policy does, with `spec.archetype`
  (the install default without one), and every `rules[].phase` must be one of the declared phase names of
  the archetype of each such crew. A name that is not declared is reported in the policy's
  `status.validationError`. A policy no crew names is checked against the install default archetype. When an
  archetype is not installed, the policy is accepted and the error notes that validation is waiting for it.
- **The crews on it take its default scheduling.** A crew that names no `CrewSchedulingPolicy` uses the
  archetype's `scheduling` block, and its `SchedulingPolicyResolved` condition says so.

## What it does not do

- **The runtime does not read the phases or the state machine.** Editing them does not change
  how a discussion runs. Editing `review`, `ratify`, `signals`, `recheck` or `secondBrief` does.
- **The discussion's phases and transitions are fixed in code.** The runtime moves a
  discussion through its own sequence: advisory, evaluating, review, synthesis, and ratify.
  That sequence does not come from the archetype.
- **The declared phases are scheduling phases.** The phases `panel` declares
  (`triaging`, `mulling`, `triage`, `evaluating`, `synthesis`) are the names a
  `CrewSchedulingPolicy` uses to choose a model per phase. They do not name the
  runtime's advisory, evaluating, review, synthesis, and ratify sequence, and there is no
  mapping between the two.
- **`role` and `on` are informational.** The operator does not interpret them.
- **A declared kind outside the runtime's table has no phase logic.** It is recorded, settles
  the agent's turn when terminal, and is shown to the synthesis; nothing else.
- **Adding an archetype adds words, not mechanics.** A new `CrewArchetype` extends the set of phase names a scheduling policy may use and carries its own behavior files. The runtime's discussion sequence stays the same.

## Related

- [Consensus Model](../../concepts/consensus-model/): the archetype concept.
- [Archetypes](../../concepts/archetypes/): the directory layout, layers and how to publish one.
- [MootArchetype](../mootarchetype/): the archetype that coordinates a Moot's crews.
- [Scheduler](../../architecture/scheduler/): how `CrewSchedulingPolicy` uses phases.
- [Models](../models/): model selection per phase.
