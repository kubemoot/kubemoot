---
name: tool-result-limits
description: "The errors a tool call gets when its result or its repetition does not fit the turn"
use: tool
placeholders: ["tool", "tokens", "available", "query_tool", "max", "marker"]
marker: ["was removed from the context window"]
---

<!-- section: marker -->
was removed from the context window

<!-- section: compacted -->
The earlier ${tool} result (about ${tokens} tokens) ${marker} because the prompt would not fit. Call ${tool} again with a narrower request if you still need it, or aggregate the data and read only the answer.

<!-- section: too-large -->
Tool result larger than the room left in the context window: ${tool} returned about ${tokens} tokens and about ${available} tokens are left. The result was not kept. Call ${tool} again with a filter, a limit, or a narrower range.

<!-- section: aggregate-hint -->
To read stored data, ask for fewer lines or rows, or aggregate it with SQL in ${query_tool} and read only the answer.

<!-- section: short -->
${tool}: result too large for the context window; call again with a filter or a limit.

<!-- section: repeat -->
You already called ${tool} ${max} times with these exact arguments and the result will not change. Change the arguments or answer from what you have.

<!-- section: cut-off -->
The tool '${tool}' failed twice with the same error and is cut off for the rest of this turn. Work from the results you already have.
