---
name: second-brief
description: "The brief_again tool the coordinator is offered with its answer, the second brief an agent is given, and what the coordinator is told before it answers"
use: tool
placeholders: ["agents", "query", "task", "shown", "missing", "agent"]
marker: []
---

<!-- section: description -->
DEFINE COMPONENT brief-again
DESCRIPTION Gather once more, before the answer, what the reports left unverified
ASSERT this can be called once for a question
ASSERT the agents that can be asked: ${agents}
WHEN a part of the question stays unverified or a report does not answer what it was asked, and another gathering could settle it THEN call this tool instead of answering
ASSERT a second brief says what was shown and what is still missing
ASSERT what stays unverified after it is said as unknown
WHEN the reports answer the question, or no gathering could settle the rest THEN answer without calling it
ASSERT a refusal is a finding, and so is a part the report verified: asking again changes neither

<!-- section: agent -->
The agent to ask, one of: ${agents}. The one that reported, or another whose lane covers what is missing.

<!-- section: task-argument -->
What the agent is to find out, stating the intent and leaving the method to the agent.

<!-- section: shown -->
What the reports so far showed about it.

<!-- section: missing -->
What stayed unverified, or what the report did not answer.

<!-- section: refused -->
ASSERT nothing was asked: each ask names one of ${agents} and states a task
ASSERT write the answer now, from the findings, and say what stays unverified

<!-- section: brief -->
[SECOND BRIEF]
ASSERT the coordinator asks you to gather once more for this question: "${query}"
ASSERT what to find: ${task}
ASSERT shown so far: ${shown}
ASSERT still unverified: ${missing}
ALWAYS examine what is still unverified by looking again, not by repeating the earlier report
ALWAYS report what you examined, and say when you could not verify it
ASSERT record your verdict with the signal tool

<!-- section: asked-again -->
Second brief to ${agent}: ${task} (unverified then: ${missing}).

<!-- section: reported -->
Its later report follows its earlier one and governs that part; what the earlier one verified still holds.

<!-- section: nothing-back -->
It did not complete its second brief: what stayed unverified stays unknown, and the answer says so.
