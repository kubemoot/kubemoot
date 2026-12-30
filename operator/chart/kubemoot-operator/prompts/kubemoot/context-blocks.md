---
name: context-blocks
description: "The headings and notes the runtime writes around the context it gathers for a turn: skills, retrieved documentation, the thread, the signals, the clarifying questions, what an agent that ran short left behind and the stored results nobody has read, a reply without findings, and the note an answer written without a synthesis ends with"
use: turn
placeholders: ["name", "source", "thread", "asker", "target", "text", "signal", "tool", "error", "limit", "agent", "count", "bytes"]
marker: []
---

<!-- section: skills -->
Skills context for this discussion:

<!-- section: skill-heading -->
--- Skill: ${name} ---

<!-- section: rag-heading -->
## Retrieved Context

<!-- section: rag-none -->
No documentation matched the question.

<!-- section: rag-source -->
### From: ${source}

<!-- section: thread-id -->
Discussion context: threadId=${thread}

<!-- section: review-not-convened -->
Review: not convened; every finding agreed and no reviewer's declared domain is touched by this answer, so nobody other than the agents named above checked it

<!-- section: question-answered -->
${asker} asked ${target}: ${text} -> answered with a revised finding (${signal})

<!-- section: question-open -->
${asker} asked ${target}: ${text} -> not answered; recorded as ${asker}'s concern

<!-- section: reengaged -->
${asker}'s concern touched ${target}'s domain, which had not weighed in: ${text} ->

<!-- section: reengaged-unanswered -->
${target} did not answer

<!-- section: reengaged-no-text -->
${target} answered (${signal}) and gave no text

<!-- section: reengaged-answered -->
${target} answered (${signal}): ${text}

<!-- section: cut-off-tool -->
the tool '${tool}' was cut off for the rest of this turn after failing twice with the same error (${error})

<!-- section: cut-off-rest -->
this finding rests on the calls that succeeded.

<!-- section: reply-cut -->
Note: this reply was cut at its limit of ${limit} tokens, so what it would have said after this point is missing.

<!-- section: reply-cut-empty -->
the reply reached its limit of ${limit} tokens before it held an answer

<!-- section: unfinished -->
Unfinished text from its latest reply (not a final answer):

<!-- section: turn-limit -->
You have used every tool call this turn allows, and no further call will run. Reply now with what you found so far: what the results you read showed, which stored results that came from, and what you have not established.

<!-- section: without-findings -->
Responded without findings.

<!-- section: unread-group -->
Not shown: from ${agent}, tool ${tool}, stored results: ${count}, ${bytes} bytes in all.

<!-- section: unreported-group -->
Opened, nothing reported: from ${agent}, tool ${tool}, stored results: ${count}, ${bytes} bytes in all.

<!-- section: not-read-notice -->
Not shown: ${count} stored results, ${bytes} bytes in all, were gathered and were either not shown to the team in full or read without a finding, so this answer covers only what the team stated from them. A narrower question gathers less and can be shown in full.
