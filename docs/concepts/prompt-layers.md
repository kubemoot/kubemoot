---
title: "Prompt Layers"
weight: 60
description: "How the words an agent is told are written as markdown files in layers (base, moot archetype, Moot, crew archetype, crew, agent), how the operator merges them, and how to replace one base file."
---

An agent is told what to do by words, and those words are files. Kubemoot ships the words it needs to run a Moot (how a subcommittee is chosen, how a recheck is asked, what a ratifier is told) as markdown and JSON Schema files, one file for each behavior. The agent runtime holds no instruction text of its own. A person who designs a Moot, a crew or an agent can read every file, and can replace any of them, without building an image.

## Who reads and writes which layer

Six people meet the same files from different sides.

| Person | What they do with prompt files |
|--------|-------------------------------|
| The Kubernetes admin | Installs Kubemoot and sees the base layer as `PromptModule` resources in the operator's namespace. Reads them with `kubectl get promptmodules`. |
| The installer | Sets the chart values and chooses the namespace the operator runs in. The base layer lands in that namespace. |
| The Kubemoot maintainers | Write and review the base files in the operator chart, and keep each file's declared placeholders and markers true. |
| The archetype author | Writes the behavior files of a [MootArchetype or CrewArchetype](../archetypes/) once, so every Moot and crew that names it shares them. |
| The Moot and crew designer | Adds files for a whole Moot, a crew, or one agent, and replaces a base or archetype file when a crew needs other words. |
| The person at the door | Asks questions. They do not change prompt files. What they type is a question, never an instruction layer. |

## The layers

Layers run from the most general to the most specific. Each has one owner.

| Layer | Where its modules live | Owned by | Who reads them |
|-------|------------------------|----------|----------------|
| `base` | `PromptModule` resources labelled `kubemoot.ai/layer: base` in the namespace the operator is installed in | The Kubemoot maintainers | Every agent of the cluster |
| `moot-archetype` | Modules labelled `kubemoot.ai/layer: moot-archetype` and `kubemoot.ai/archetype: <name>`, in the namespace the operator is installed in | The MootArchetype's author | Every agent of a Moot that runs on that archetype |
| `moot` | Modules labelled `kubemoot.ai/layer: moot` in the agent's namespace (the Moot's namespace) | The Moot's designer | Every agent of that Moot |
| `crew-archetype` | Modules labelled `kubemoot.ai/layer: crew-archetype` and `kubemoot.ai/archetype: <name>`, in the namespace the operator is installed in; files of one role also carry `kubemoot.ai/role: <role>` | The CrewArchetype's author | Agents of crews that run on that archetype |
| `crew` | The modules in the agent's `spec.promptRefs`. A module with no layer label is a crew module. | The crew's designer | Agents that list them |
| `agent` | Modules labelled `kubemoot.ai/layer: agent` and `kubemoot.ai/agent: <agent name>` in the agent's namespace | The agent's designer | That one agent |

The two archetype layers are rendered from the directory of an archetype in the chart; see [Archetypes](../archetypes/). An archetype layer holds the behavior every crew of that kind shares, so a crew holds only what is its own and overrides a file where it differs.

**The role rule.** In the `crew-archetype` layer an agent takes the files that name no role, then the files of its `spec.discussRole`. A role file replaces a role-less file of the same name in the same layer. An agent whose `discussRole` the archetype does not declare takes only the role-less files and shows the condition `ArchetypeRole` `False`.

Each module provides one file. `spec.file` names it (`ratify.md`, `subcommittee-selection.schema.json`). A module with no `spec.file` provides `<module name>.md`, which is how every module written before layers keeps working: it is a system file in the crew layer.

## How the operator merges the layers

The operator builds each agent's policy `ConfigMap` and the agent reads it as files.

1. It gathers the modules of the layers for the agent.
2. For each file name, the module in the highest layer wins. The same file name in a higher layer replaces the lower file. A new name adds a file.
3. Two modules of one layer that give the same file name are an error, and the Agent shows it as a condition. Neither is picked silently.
4. Files whose `use` is `system` join into `system.txt`: by layer (base first, agent last, so the more specific text comes later), within the `crew-archetype` layer the role-less files before the role files, then by `spec.order`, then by module name, then by file name, with a blank line between them.
5. Files whose `use` is `turn`, `tool` or `schema` are written under their own file name in the same `ConfigMap`. The runtime reads them by name.
6. `layers.json` records, for each file, the layer (and, for a role file, the role) and the module it came from.

Every file and `layers.json` go into the hash of the pod, so any change to any file rolls the agent. `kubectl kmoot prompt show AGENT --layers` prints the result, naming the layer of each file, including `moot-archetype` and `crew-archetype`.

If a file the runtime reads is in no layer, the Agent gets the condition `BasePromptFiles` set to `False` with the reason `BaseFileMissing`, and a turn that needs the file fails with a message that names it. The runtime never answers with built-in text.

## What a file looks like

A file opens with frontmatter between two `---` lines, then the text.

```markdown
---
name: recheck
description: "The end of the message an agent answers when another agent asks it a question about its finding"
use: turn
placeholders: ["asker"]
marker: ["[RECHECK]"]
---

[RECHECK] ${asker} asked you the question above about your finding. Run your assessment again ...
```

| Key | Meaning |
|-----|---------|
| `name`, `description` | What the file is, in the style of a skill. |
| `use` | `system` (joins the system prompt), `turn` (the words of one turn the runtime builds), `tool` (words about a tool or its results) or `schema` (a JSON Schema for an answer). |
| `placeholders` | The `${name}` values the runtime fills in. |
| `marker` | Strings the runtime matches in the text later, so a replacement must keep them. |
| `schema` | The schema file that describes the answer this file asks for. |

The operator reads the frontmatter and does not pass it to the agent. A file with several texts marks each one with a line `<!-- section: name -->`, and the runtime reads a section by name.

JSON Schema files carry no frontmatter. Their `use` is `schema`. The fields the code reads stay required: a replacement may add optional fields and may not drop a required one.

## Replace a base file

To give one crew other words for a base behavior, ship a `PromptModule` with the same `spec.file` in a higher layer.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: PromptModule
metadata:
  name: my-recheck
  labels:
    kubemoot.ai/layer: crew
spec:
  file: recheck.md
  content: |
    ---
    name: recheck
    use: turn
    placeholders: ["asker"]
    marker: ["[RECHECK]"]
    ---

    [RECHECK] ${asker} questions your finding above. Check it again, reply, and signal your verdict.
```

List the module in each agent's `spec.promptRefs` (or label it `moot` or `agent` instead). The webhook refuses the module when:

- its `use` differs from the base file's,
- its `placeholders` or `marker` lists differ from the base file's, or its text does not contain a declared marker,
- it lacks a `<!-- section: name -->` that the base file holds: the runtime reads sections by name, so an override carries all of them,
- it is a schema that drops a field the base schema requires,
- its file name is a path, holds `..`, or is `system.txt` or `layers.json`.

The checks keep the runtime from looking for a string the model was never given, or filling a placeholder that is no longer there.

## The base files

The operator chart ships them under `prompts/kubemoot/`. Helm renders each into a `PromptModule` named `kubemoot-base-<file name>` with dots turned into hyphens. Markdown is rendered as written: no template function runs on it.

| File | Use | What it says |
|------|-----|--------------|
| `advisory.md` | turn | The brief advisory the coordinator asks for when reasoning-based selection failed |
| `subcommittee-selection.md` | turn | The combined selection and brief call, with the answer shape (sections `prompt`, `shape`, `shape-skills`) |
| `triage.md` | turn | The coordinator's pick of agents from their resumes |
| `evaluation-triage.md` | turn | What an agent is asked to decide whether it can contribute |
| `conversation-context.md` | turn | How earlier turns are introduced, one section for each place they appear |
| `discussion.md` | turn | How an agent is told it is in a team discussion |
| `claims.md` | turn | How an agent writes claims that point to their sources, when a crew turns sourced claims on |
| `recheck.md` | turn | The end of the message an asked agent answers |
| `recheck-answered.md` | turn | The end of the message the asker answers once its question is answered |
| `reengage.md` | turn | The end of the message a re-convened domain owner answers |
| `recheck-relay.md` | turn | What the coordinator relays: a question, an answer, a concern |
| `second-brief.md` | turn | The `brief_again` tool, the message an agent briefed again answers, and how the second reports are introduced to the synthesis |
| `ratify.md` | turn | What a ratifier is told when its crew ships no `ratify-prompt` module |
| `ratify-revision.md` | turn | The rules the coordinator follows when it revises a draft |
| `synthesis-files.md` | turn | What the thread's file descriptions mean to the synthesizer |
| `memory.md` | turn | How crew memory is introduced and what each scope is |
| `tool-less.md` | turn | What a model is told when no tool-capable model was available |
| `tool-result-standin.md` | tool | What a model sees in place of a result that does not fit |
| `tool-result-limits.md` | tool | The errors a tool call gets when its result or its repetition does not fit |
| `signal-tool.md` | tool | The signal tool: its description, its parameters, its answers |
| `careful-worker.md` | system | How every agent works: say when you do not know, report "I could not verify" as a finding, name the assumption you made |
| `peer-answer.md` | turn | The label of an answer from another crew |
| `turn-context.md` | turn | The line every turn starts with: the date and zone, the namespace and crew the agent runs in, and who the caller is (the agent sidecar of a harness agent reads the same file) |
| `context-blocks.md` | turn | The headings and notes written around the context a turn gathers: skills, retrieved documentation, the thread, the review and clarifying-question lines of the signal context, and what an agent that ran out of turns leaves behind (the sidecar reads the skill headings from it) |
| `call-manifest.md` | tool | What the file descriptions an agent's contribution carries say in words: where the results are, what a call line holds, what an empty or missing result means |
| `advisory.schema.json` | schema | The advisory answer |
| `subcommittee-selection.schema.json` | schema | The selection and brief answer (skills optional) |
| `triage.schema.json` | schema | The pick of agents |
| `claims.schema.json` | schema | A claim and what backs it |

What the runtime matches stays in code and is not prose: message types, field names, the bracketed structural lines of a discussion (`[CALL ...]`, `[WORKSPACE ...]`, `[END RESULT]`), and the words `AGREE`, `CONCERN`, `BLOCK`, `REMEMBER:` and `REMEMBER_PERSON:`. A phrase the runtime matches inside the text of a file is not held in code: the file holds it in a section of its own (`marker`, `footer-prefix`), declares it in its `marker` frontmatter, and the runtime reads it from the file, so an override that changes it is refused and a file can never drift from the match. Notices and answers a person reads, errors, log lines and metric descriptions stay with the code that sends them; a line of that kind in the agent runtime that speaks to its reader as "you" carries the comment `person-facing`, and a fitness function (`agent-runtime-holds-no-prompt-prose`) fails any other.

The Go components that speak to a model read their words the same way, through `promptfiles` in the operator module. The agent sidecar of a harness agent reads `turn-context.md` and `context-blocks.md` from the agent's policy directory. The crew liaison reads `liaison-hints.md` (the instructions its tool results carry) from a ConfigMap the chart ships from `prompts/liaison/` and mounts at `/etc/kubemoot/prompts`; it is not a PromptModule, because the liaison is not an Agent. The name, the description and the parameter descriptions of an MCP tool live with the code of the tool server, because they are the tool contract any client reads and an adopted server cannot move them; an instruction a tool returns in its result is model text and lives in a prompt file. In both, a missing file or section is an error that fails the turn or stops the door at start.

## Upgrade notes

The operator hashes every file of an agent's prompt into the pod's prompt hash. The first operator upgrade that ships the base layer therefore rolls every agent once, because each agent's policy ConfigMap gains the base files. While base modules land (a chart upgrade applies its PromptModules one by one) an agent can roll a few more times, once for each reconcile that sees a different set of files. The roll is a rolling update of the agent's Deployment; there is no debounce timer, because the operator's transitions follow state and not elapsed time.

A module with no `spec.file` is a legacy module: it joins the system prompt under the key `legacy/<module>.md`, which no base file can have, so a module named `ratify` never replaces `ratify.md`.

An override must hold every section of the base file it replaces. An existing override that lacks
one is rejected: the base file is used, the Agent shows `PromptOverrideRejected`, and the webhook
refuses a create or update of the module.

A module with a malformed file or frontmatter, or one that replaces a base file and changes what the runtime depends on in it, is left out of the merge. The Agent shows the condition `PromptOverrideRejected` naming the module and the reason, and the other modules still merge.

## Follow-up after the fitness run

`advisory.md` keeps the dash it was moved with ("multiple layers - this is normal" in its source). After the fitness run that measures the base layer, change that dash to a colon, so the move itself stays a measurement of nothing but the move.

## See also

- [`PromptModule` reference](../../reference/promptmodule/)
- [Archetypes](../archetypes/)
- [Crews and agents](../crews-and-agents/)
- [Writing agents and ADL](../../user-guides/write-agents-and-adl/)
