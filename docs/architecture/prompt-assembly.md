---
title: "Prompt Assembly"
description: "What goes into the system message and the user message of each model call an agent makes, which parts are stable and which change per call, and the order that keeps a model server's prefix cache hitting."
weight: 12
---

> **Audience:** agent-runtime and operator developers; anyone reading the hit rate of a model server's prefix cache.

A model server that caches prompt prefixes (vLLM's prefix caching, for one) reuses the work of a
call only when the call begins with the same tokens as an earlier one. Kubemoot therefore builds
every prompt in one order: **stable parts first, per-call parts after**. A part is *stable* when it is
the same for every call of that agent (or crew) and *per-call* when the question, the discussion or
the moment changes it.

Within the stable part the order is fixed: PromptModules in their `order`, then the turn context
line, with no map iteration order and no clock time anywhere. The tool list is sorted by tool name
wherever it appears (the `${agent.tools}` placeholder, the triage prompt's tool names, and the tool
definitions sent with the request), whatever order the gateway listed the tools in.

The turn context line is stable for a day and a caller: it holds the asker's date (never a clock
time), the namespace and crew, and, only when the crew exposes the caller to its agents, the caller's
handle. It sits after the PromptModules, so the long shared part is the same across callers and days.

## Per call kind

S marks a stable part and P a per-call part, in the order they are sent.

| Call kind | System message | User message |
|-----------|----------------|--------------|
| Agent turn, tool loop (`ChatService.directChat`, also ratification and recheck turns) | S PromptModules (tool names sorted); S turn context line; P retrieved context (RAG); P crew memory recalled for the question; P `Discussion context: threadId=` | P earlier turns of the conversation, then P the question or the discussion text. The tool definitions travel in the request's tool list, sorted by name. |
| Agent triage ("should I contribute?", `DiscussionSubscriber`) | S agent identity and description; S tool names (sorted); S the question asked and the two allowed replies; P the coordinator's technologies for the thread; S turn context line (it follows the thread's line, so it is outside the shared prefix; the shared part is the identity, the tool names and the question) | P the discussion text |
| Coordinator reasoning select + brief | S coordinator PromptModules; S turn context line | S crew capability catalog; P earlier conversation turns; P the question; S the JSON shape reminder (kept last on purpose: it is the instruction closest to the reply) |
| Coordinator triage selection (the fallback after the reasoning call fails) | S coordinator PromptModules; S turn context line | S the selection header; S the agent resumes (P when a semantic pre-filter chose them for this question); P earlier conversation turns; P the question; P the advisory; S the selection instruction and JSON shape |
| Coordinator legacy advisory (fallback) | S coordinator PromptModules; S turn context line | S the header and the fixed guidance; P earlier conversation turns; P the question; S the JSON shape |
| Synthesis | S coordinator PromptModules; S turn context line | P signal context, the file rules and the contributions of the thread (all per thread) |
| Ratification revision | S coordinator PromptModules; S turn context line | P the thread's input, the draft and the objections |
| Onboarding and other no-tool calls | S the agent's PromptModules; S turn context line | P the call's own text |

The fitness judge runs as an agent of its own crew, so its calls are the rows above.

## What changed in this order

- The coordinator's reasoning prompt, its triage-selection prompt and its legacy advisory prompt put
  the crew catalog or the fixed guidance before the conversation and the question. Each keeps its
  closing instruction last. The content is unchanged; only the order of the parts moved.
- An agent's default triage template moves the thread's technologies line to the end. A crew that
  sets its own triage template (`discuss.triagePrompt`) keeps its own order; put `{advisory_technologies}`
  last in it to share the prefix across threads.
- The tool list the model receives is sorted by name.

## What stays per call

The question, the discussion text, retrieved context, recalled memory and the thread id are always
per call, and so is anything the calls of a thread produce. They follow the stable part and are never
moved ahead of it. A cache hit is the work of the stable part only; the rest is computed on every call.

## Tests

`ChatServicePromptOrderTest`, `DiscussionOrchestratorPromptOrderTest` and `DiscussionSubscriberPromptOrderTest`
pin the order: each prompt holds the same lines it held before the reorder, two calls with different
questions share a byte-identical prefix that covers every stable part, and the tool list renders the same
whatever order the tools arrive in.
