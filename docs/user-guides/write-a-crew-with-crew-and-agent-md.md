---
title: "Write a Crew with CREW.md and AGENT.md"
weight: 22
description: "Lay out a crew's prompts as markdown files: CREW.md for the crew, AGENT.md for each agent, order.yaml for their order, an archetype for how the discussion runs, and a check of the merged result."
---

A crew's prompts are markdown files. `CREW.md` holds what every agent of the crew shares, and each agent's `AGENT.md` holds that agent's own text. How the agents work together (signals, the turn, settling, the coordinator's synthesis) comes from the crew's [archetype](../../concepts/archetypes/), so the files hold only what is the crew's own. This guide lays out the files, shows the frontmatter, chooses an archetype, replaces a base or archetype file, and checks the result. The merge rules are in [Prompt Layers](../../concepts/prompt-layers/); the ADL form of the text is in [Write Agents & ADL](../write-agents-and-adl/).

## Lay out the files

```text
my-crew/
  prompts/
    order.yaml
    crew/
      CREW.md
    agents/
      my-coordinator/
        AGENT.md
      my-guide/
        AGENT.md
```

`kubectl kmoot crew init my-crew --chart` scaffolds this layout. Each file renders as one `PromptModule`:

| File | Module name | Layer label |
|------|-------------|-------------|
| `prompts/crew/CREW.md` | the crew's name | `kubemoot.ai/layer: crew` |
| `prompts/agents/<agent>/AGENT.md` | `<agent>` | `kubemoot.ai/layer: agent` and `kubemoot.ai/agent: <agent>` |

Every module sets `spec.file` to the file name (`CREW.md` or `AGENT.md`) and holds the file, frontmatter included, in `spec.content`. An agent lists the crew's module and its own in `spec.promptRefs`:

```yaml
spec:
  discussRole: tooler
  promptRefs: [my-crew, my-guide]
```

## Write the frontmatter

Each file opens with frontmatter between two `---` lines, in the style of a skill:

```markdown
---
name: my-guide
description: "A guide who explains why and how for a curious reader"
use: system
---

DEFINE DOMAIN my-guide
DESCRIPTION A guide who explains why and how for a curious reader

ALWAYS explain the mechanism behind a "why" question
NEVER fabricate a fact, a source or a name to fill a gap
```

`use: system` joins the file into the agent's system prompt. The operator reads the frontmatter and does not pass it on. The other keys are in [Prompt Layers](../../concepts/prompt-layers/#what-a-file-looks-like).

## Set the order

`prompts/order.yaml` gives each module its `spec.order`, by module name. Lower comes earlier among the files of one layer. A layer's files always come before the next layer's, so `CREW.md` precedes every `AGENT.md`.

```yaml
my-crew: 10
my-guide: 30
my-coordinator: 50
```

## Choose an archetype

The crew names the CrewArchetype it runs on in `Crew.spec.archetype`, and its Moot names a MootArchetype:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Crew
metadata:
  name: my-crew
spec:
  archetype:
    name: panel
```

The `panel` archetype is the coordinator-facilitated flow: a coordinator opens the turn, the specialist whose lane it is answers, and the coordinator writes the answer. Each agent's `spec.discussRole` picks the role files it takes. `kubectl kmoot crew init my-crew --archetype <name>` writes the choice, and `kubectl kmoot archetype list` shows what is installed. Leaving it out applies the install default and says so in the `ArchetypeResolved` condition; naming it declares what the crew runs on. See [Archetypes](../../concepts/archetypes/#choosing-an-archetype).

## Replace a base or archetype file

To give the crew other words for a behavior the base layer or the archetype sets, ship a file of the same name in the crew's layer. A file name selects the file below it, whatever the module is called:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: PromptModule
metadata:
  name: my-participation
  labels:
    kubemoot.ai/crew: my-crew
    kubemoot.ai/layer: crew
spec:
  file: participation.md
  content: |
    ---
    name: participation
    description: "How an agent of this crew takes part"
    use: system
    ---

    DEFINE DOMAIN my-participation
    DESCRIPTION How an agent of this crew takes part

    ASSERT every agent of this crew answers; none stands aside
```

List it in each agent's `spec.promptRefs`, or label it `moot` or `agent` instead. The webhook refuses a replacement that drops a marker or placeholder the runtime depends on; the rules are in [Prompt Layers](../../concepts/prompt-layers/#replace-a-base-file).

## Check the result

```bash
kubectl kmoot prompt show my-guide --layers -n my-crew
```

The command prints the agent's merged prompt and names the layer and module each file came from, so a replaced file shows the crew's layer and a file the archetype supplies shows the archetype's. An agent that shows a condition (`PromptOverrideRejected`, `ArchetypeRole`) names the module and the reason; `kubectl describe agent my-guide -n my-crew` lists them.

## See also

- [Prompt Layers](../../concepts/prompt-layers/)
- [Archetypes](../../concepts/archetypes/)
- [`PromptModule` reference](../../reference/promptmodule/)
- [Compose a Crew](../compose-a-crew/)
