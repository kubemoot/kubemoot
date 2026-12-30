---
name: reading
description: "What the coordinator asks to decide who reads the stored results nobody has read, and what each reader is asked; the methodology is in the coordinator's own prompt"
use: turn
placeholders: ["query", "groups", "readers", "shape", "agent", "tool", "count", "bytes", "pattern", "keys", "find", "stored", "key", "args", "rows", "tasks", "atOnce"]
marker: ["[READING]"]
schema: reading.schema.json
---

<!-- section: decide -->
The team is ready to answer. Some results its tools stored were never shown to the team, so the team has not checked what they hold.

User question: "${query}"

Stored results the team has not been shown, by the agent and tool that produced them:
${groups}

Agents that can read stored results (capability catalog):
${readers}

Decide which of these results must be read to answer the question, which agent reads them, and what it has to find. Choose a reader by what its description says it does. Ask for no reading the answer does not need.

Each reading you list is one task: one turn of its reader, with a limited number of tool calls in all, and some of them go to looking around and to calls that do not work. A reader that runs out of calls has not finished. Tasks run at the same time, also those of one reader. So make several small tasks rather than one large one: give each task one thing to find and only the results one turn can read, judging by their tools, rows and bytes. You may list up to ${tasks} tasks, at most ${atOnce} of them for one reader.
Follow your instructions and respond with one JSON object, no markdown fences:
${shape}

<!-- section: shape -->
{"readings": [{"reader": agent name, "keys": [stored result keys, or a group's pattern], "find": what to find, in your own words}]}
An empty list means nothing more needs to be read.

<!-- section: group -->
- from ${agent}, tool ${tool}: ${count} stored results, ${bytes} bytes in all; pattern for all of them: ${pattern}; keys: ${keys}

<!-- section: group-result -->
  ${key}: rows ${rows}, ${bytes} bytes

<!-- section: task -->
[READING] A question is about to be answered, and stored results it may rest on have not been shown to the team.
[READING] User question: "${query}"
[READING] What to find: ${find}
[READING] Stored results to read: ${keys}
[READING] What the store holds under them: ${stored}
[READING] Those lines say what each result is, so no call is needed to find that out. A turn has a limited number of tool calls: where one query over a pattern answers for many results, use it.
[READING] Read them with your workspace read tools, asking only for the part you need. Say what you found and which stored results it came from. If a call is refused as too large, ask for less. If you could not read them or make sense of them, say that in your reply.

<!-- section: stored-call -->
${key} is from tool ${tool}, arguments ${args}, rows ${rows}, ${bytes} bytes

<!-- section: stored-group -->
${key} is ${count} results of tool ${tool} readable as one table, rows ${rows}, ${bytes} bytes in all

<!-- section: stored-unknown -->
nothing is recorded about ${key}
