---
title: "PromptModule CRD"
description: "The PromptModule resource: a named prompt file in a layer. Every spec field, the layer and agent labels, how modules merge into an agent's policy files, and what the webhook refuses."
weight: 12
---

## Overview

A `PromptModule` holds one prompt file: some text an agent is told, or a JSON Schema for an answer. Agents compose their prompt from modules through [prompt layers](../../concepts/prompt-layers/). It is namespaced (short name `pm`) and its API is `kubemoot.ai/v1alpha1`.

## Spec

| Field | Type | Default | Meaning |
|-------|------|---------|---------|
| `content` | string | required | The text of the file. A module with `file` set may open with frontmatter (`name`, `description`, `use`, `placeholders`, `marker`, `schema`); the operator reads it and does not pass it on. |
| `order` | integer | 100 | Where a `system` file sits among the files of its layer (lower is earlier). |
| `file` | string | none (a legacy module) | The file this module provides, such as `ratify.md` or `subcommittee-selection.schema.json`. Letters, digits, `.`, `-` and `_`, at most 128 characters, no `/`, no `..`. `system.txt`, `layers.json` and `model-binding.json` are reserved. The same name in a higher layer replaces the file below it. |
| `use` | `system`, `turn`, `tool` or `schema` | the file's frontmatter, else `system` | `system` joins `system.txt`. The others are written to the agent's policy files under their own name. |

A module with no `file` is a legacy module: its `content` is always a `system` file, joined into `system.txt` by layer, `order` then name, as before. `use` other than `system` without a `file` is refused by the webhook (and ignored by the operator where the webhook is off). A legacy module never replaces a base file, whatever it is named.

## Labels

| Label | Values | Meaning |
|-------|--------|---------|
| `kubemoot.ai/layer` | `base`, `moot`, `crew`, `agent` | The layer. Unset means `crew`. `base` is read only in the namespace the operator is installed in. |
| `kubemoot.ai/agent` | an Agent name | With layer `agent`: the agent the module is for. |
| `kubemoot.ai/answers` | `onboarding`, `rtfm` | The module replaces the default module of that internal agent. It provides the file `answers-<kind>.md`. |

## Status

| Field | Meaning |
|-------|---------|
| `ready` | The module is valid and available. |
| `conditions` | Latest observations. |

## What the operator does with modules

The merge, the files written to the agent's policy `ConfigMap` (`system.txt`, one key for each non-system file, `layers.json`), the hash that rolls the pod and the `BasePromptFiles` condition on the Agent are described in [prompt layers](../../concepts/prompt-layers/). The base files are listed there.

## What the webhook refuses

- A `file` that is not a plain file name.
- Frontmatter that does not parse, that opens and never closes, or that names an unknown `use`.
- A `schema` file whose content is not JSON.
- A module that replaces a base file and changes its `use`, its declared `placeholders` or `marker`, or whose text lacks a declared marker.
- A schema that replaces a base schema and drops a field the base requires.

## Example

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: PromptModule
metadata:
  name: pilot-ratify
  namespace: pilot
  labels:
    kubemoot.ai/layer: moot
spec:
  file: ratify.md
  content: |
    ---
    name: ratify
    use: turn
    marker: ["[RATIFY]"]
    ---

    [RATIFY] Check the draft above against your own results. Open your reply with AGREE, CONCERN or BLOCK.
```

Print an agent's effective prompt with `kubectl kmoot prompt show AGENT --layers`.
