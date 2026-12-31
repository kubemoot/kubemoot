---
title: "Archetypes"
weight: 55
description: "How archetypes carry the behavior that crews share: MootArchetype for how crews work together, CrewArchetype for how a crew's agents work together, written once as markdown and overridden by a crew only where it differs."
---

Crews that follow the same pattern teach their agents the same things: stay in your lane or say you have nothing to add, never mention the discussion to the person, say what you could not verify, settle a turn by signals. An **archetype** holds that shared behavior once, so each crew carries only what is its own.

## Two archetypes, by what they coordinate

| Archetype | Coordinates | Holds |
|-----------|-------------|-------|
| [`MootArchetype`](../../reference/mootarchetype/) | The crews of a Moot | How a crew asks another crew, how it asks the Moot for help (a seat, a sub-crew), and the recruit limits the operator enforces |
| [`CrewArchetype`](../../reference/crewarchetype/) | The agents of a crew | The discussion among them (phases, signals, recheck, review, ratify), their roles and the craft of each role |

Both are cluster-scoped and ship in the operator chart: the MootArchetype `commons` and the CrewArchetype `panel`. The `panel` archetype is the coordinator-facilitated flow described in [Consensus Model](../consensus-model/#consensus-archetypes): a coordinator opens the turn, the specialists whose lane it is answer, and the coordinator settles the turn and writes the answer. Other archetypes (a hierarchy, a debate) are installed beside it the same way.

## An archetype is a directory

An archetype is a directory of the chart, authored like a skill:

```text
archetypes/
  moot/commons/
    ARCHETYPE.md
    asking-a-crew.md
    asking-for-help.md
  crew/panel/
    ARCHETYPE.md
    participation.md
    roles/
      coordinator/
        opening.md
        decision.md
        synthesis.md
```

`ARCHETYPE.md` has two parts. Its frontmatter holds only the meta the operator reads and enforces (the description, and for a CrewArchetype the roles, phases, signals and limits). The chart renders it into the cluster-scoped resource. Its body is an overview for the agents. Every other `.md` is a behavior file, named for the behavior, with no `-prompt` or `-system` suffix.

A small archetype:

```markdown
---
description: "Two agents draft and check: the drafter writes, the checker reviews once."
roles:
  - name: drafter
    description: "Writes the answer."
  - name: checker
    description: "Reviews the draft once."
signals:
  - name: agree
    meaning: "The draft stands."
  - name: concern
    meaning: "The draft states something you could not verify. Say what."
---
DEFINE DOMAIN pair
DESCRIPTION How a drafter and a checker work together
ASSERT the drafter writes the answer; the checker reviews it once and signals
```

A behavior file beside it, `roles/checker/review.md`, may name the signals it relies on:

```markdown
---
signals: [agree, concern]
---
DEFINE DOMAIN pair-review
DESCRIPTION What the checker looks for
ASSERT the checker compares each claim in the draft with what the drafter's sources show
```

The webhook refuses a behavior file that lists a signal its archetype does not declare in `ARCHETYPE.md`.

The chart renders every `.md` into a `PromptModule` in the operator's namespace. An archetype that is not installed (no `MootArchetype` or `CrewArchetype` resource of its name) adds none of them. The overview file is named `moot-archetype-<name>.md` or `crew-archetype-<name>.md`. Each module carries the labels `kubemoot.ai/layer` (`moot-archetype` or `crew-archetype`), `kubemoot.ai/archetype` (the name), and for a role file `kubemoot.ai/role`. The status of the archetype resource lists the files it resolved.

## Layers

The archetype layers sit between the base files and the crew's own:

```text
base < moot-archetype < moot < crew-archetype < crew < agent
```

A later layer wins: the same file name replaces the file below it, and a new name adds a file. System files join the prompt in layer order. The full merge rules, the role rule and `layers.json` are in [Prompt Layers](../prompt-layers/).

To change one behavior for one crew, ship a file of the same name in the crew's layer. A fitness judge, for example, never stands aside and answers only in its JSON format, so its crew replaces `participation.md` with its own. Inspect the result with `kubectl kmoot prompt show AGENT --layers`.

Who takes a turn is one behavior a crew sets without replacing a file. The panel's `opening.md` chooses specialists from their résumés and expects most turns to need one, unless the crew's own role says who takes every turn: a crew that wants two independent readings of each question says so in its coordinator's role, and both are briefed.

Every crew answers general questions, and a crew does not need to declare it. The panel's coordinator files say that at any turn, also after turns about the crew's own subject, a question that needs none of the specialists (a greeting, general knowledge, a question about the conversation) is answered by the coordinator, best-effort, in the `answer` member of its selection. Algorithm work is the exception: a calculation, or any filtering, extraction, transformation or streaming of data, however small, is run as a program and not recalled, because a model's recall of such results is unreliable. It goes to a specialist whose description says it runs programs, when the crew has one, so say so in that agent's description; a crew with none answers best-effort and says the result was not computed. A question outside the crew's domain is answered too, as general knowledge and not as something read from a system. Kubemoot's [general-question scenarios](../../user-guides/define-fitness-functions/#general-questions-run-in-every-crew) check it in every crew. A crew that turns [`answerDirectly`](../consensus-model/#the-choice-in-advisory) off does not publish that `answer`: a selection of nobody takes the fallback selection, which can choose specialists, and the coordinator then writes the answer through the synthesis.

## Roles

A CrewArchetype declares roles. Each agent names its role in `spec.discussRole`, and takes the archetype's role-less files and then the files under `roles/<role>/`. The `panel` archetype declares `coordinator`, `tooler`, `analyst` and `researcher`; its coordinator files are `opening.md`, `decision.md` and `synthesis.md`. An agent whose `discussRole` the archetype does not declare takes only the role-less files, and its Agent carries the condition `ArchetypeRole` `False` ([Agent](../../reference/agent/#specdiscussrole)).

## Choosing an archetype

A Moot names its MootArchetype with `spec.archetype`, and a Crew names its CrewArchetype with `spec.archetype`:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Crew
metadata:
  name: hello
spec:
  archetype:
    name: panel
```

Unset, the install default applies: the chart values `archetypes.defaultMoot` (`commons`) and `archetypes.defaultCrew` (`panel`). The resource then carries the condition `ArchetypeResolved` `True` with reason `ArchetypeDefaulted`, which recommends naming one so the crew declares what it runs on. Naming one gives reason `ArchetypeNamed`; naming one that is not installed gives `False` with reason `ArchetypeNotFound`.

A Moot may limit its crews with `spec.allowedCrewArchetypes`. A crew that names an archetype outside the list gets `ArchetypeResolved` `False` with reason `ArchetypeNotAllowed` and runs on the Moot's default: the install default CrewArchetype when the list allows it, else the first one listed. A sub-crew copies its definition's Crew spec, so it keeps the archetype. A [`CrewSchedulingPolicy`](../../architecture/scheduler/) names no archetype and no crew: its phases are validated against the archetype of each crew that names it in `spec.schedulingPolicyRef`.

A crew archetype can also carry a default scheduling policy in `spec.scheduling`. A crew that names no policy uses its archetype's, and the Crew's `SchedulingPolicyResolved` condition says which applied; the `panel` archetype ships the common one (tool calling required on mulling, triage ranked by measured speed, a middle quality bias).

## Publish an extra archetype

The defaults ride in the operator chart, so every operator release carries them. An extra archetype is its own Helm chart:

1. Use the same directory layout (`archetypes/moot/<name>/` or `archetypes/crew/<name>/`) and copy the operator chart's `templates/archetypes.yaml`, the renderer.
2. Install it as one more release (with Flux, one more `HelmRelease` beside the operator's). Versions come from git tags only.
3. Name it from a Moot or Crew with `spec.archetype`.

The operator needs the `CrewArchetype` CRD for any of this. A plain `helm upgrade` does not update CRDs, because Helm never upgrades the `crds/` directory of a chart: apply them first with `helm show crds <chart> | kubectl apply --server-side -f -`, then upgrade ([Installation](../../introduction/installation/#install-the-operator)). A Flux `HelmRelease` with `upgrade.crds: CreateReplace` applies them itself and needs nothing more.

`kubectl kmoot archetype list` shows every installed archetype of both kinds: name, kind, description, roles, signals and files.

## What stays in the crew

An archetype holds how agents work together. A crew keeps what makes it that crew:

- its audience and register (who it answers and in what voice),
- its lane: what each agent is for,
- its domain rules, tools and sources,
- an override of an archetype file where its behavior differs.

## See also

- [Prompt Layers](../prompt-layers/)
- [MootArchetype](../../reference/mootarchetype/) and [CrewArchetype](../../reference/crewarchetype/)
- [Consensus Model](../consensus-model/)

## What the operator checks

The operator reads every archetype resource and its files and reports on the resource's status. The `SignalsDeclared` condition is `False` with reason `UndeclaredSignal` when a behavior file lists, in its `signals` frontmatter, a signal its archetype does not declare; the message names each file and signal. A MootArchetype declares no signals, so a signal named in one of its files is undeclared. The PromptModule webhook refuses such a file when it is applied by hand, but it skips the files a chart renders, so this condition is how an archetype chart installed on any cluster is checked. The `ArchetypeResolved` condition on a Crew or a Moot follows the archetype it runs on: it changes when that archetype is installed, removed or edited. A change to an archetype's file re-renders the prompt of every agent that runs on that archetype.
