---
name: signal-tool
description: "The signal tool: how an agent records its verdict on a discussion, and what the tool answers"
use: tool
placeholders: ["kinds", "kind", "to"]
marker: []
---

<!-- section: description -->
Record your verdict on the discussion. Call it when your work is done, with the kind that fits; your reply text stays your finding, and what you write beside this call is posted with it, except where your tools' output is posted raw, without stored files: then only that output is posted. Kinds:

<!-- section: kind -->
The kind of verdict, one of the kinds above.

<!-- section: statement -->
The claim, doubt or question, in a sentence or two.

<!-- section: reason -->
Why, from your results.

<!-- section: evidence -->
Optional: a stored-result key, or a short quote from a result.

<!-- section: doubted -->
Only for a concern, which is a doubt about a claim in another agent's finding: the claim you doubt, quoted from the finding or in a sentence.

<!-- section: contradiction -->
Only for a concern: what contradicts the claim you doubt, a stored-result key or a short quote. A concern that names the claim you doubt and what contradicts it asks the agent concerned to answer; any other concern is recorded as your note and wakes nobody.

<!-- section: domains -->
Optional, for ${kinds}: the domains your statement touches, in your own words, taken from the domain names the crew's resumes declare. An agent that owns a domain you name and has not weighed in is asked to answer it.

<!-- section: to -->
The agent the signal is said to, by name.

<!-- section: to-required -->
Required for: ${kinds}.

<!-- section: to-rechecking -->
For ${kinds}, name the agent whose claim you doubt, and it is asked to recheck it.

<!-- section: to-optional -->
For ${kinds}, you may name the agent whose claim you doubt.

<!-- section: error-kind -->
kind must be one of ${kinds}, not '${kind}'

<!-- section: error-to -->
a ${kind} is said to one agent: name it in ${to}

<!-- section: next-question -->
the agent rechecks and answers; you are then asked to signal again

<!-- section: next-recorded -->
your verdict is recorded; do not signal again, write your answer now: only what is new, and do not repeat what you already wrote
