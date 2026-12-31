---
title: "Signals & Protocol"
weight: 30
description: "agree / concern / block / stand_aside and the discussion phases."
---

Agents in a crew never call each other directly. They publish to a message bus
(NATS JetStream), and every contribution carries a **signal** that says how it relates
to the emerging answer. The signals plus a phase model are the whole protocol - there
is no central controller issuing commands.

## Consensus signals

| Signal | Meaning |
|--------|---------|
| `agree` | This contribution supports the emerging answer. |
| `concern` | A reservation that should be weighed before the crew settles. In the `panel` archetype it can name the agent whose claim it doubts in `metadata.signalTo`: that agent is then asked to recheck, as for a `question` (see [Clarifying questions](../consensus-model/#clarifying-questions)). The concern wakes that agent only when it also names the claim of the finding it doubts (`metadata.signalDoubted`) and what contradicts it (`metadata.signalContradiction`). A concern naming no agent, or no doubted claim and contradiction, stays a note on the table and reaches the synthesis as the reviewer's note. |
| `stand_aside` | No relevant contribution; abstain without blocking. With `metadata.reason` set to `accelerator-busy`, `model-too-large`, or `prompt-too-large`, the agent was willing but could not get an accelerator (see below). |
| `block` | A strong objection that should stop the answer as it stands. |
| `failure` | The agent tried and could not complete - surfaced as a first-class signal, not hidden behind silence. |
| `question` | A clarifying question to the agent that made a finding, named in `metadata.signalTo`. Not terminal: the asker signals again once it is answered (see [Clarifying questions](../consensus-model/#clarifying-questions)). |

The kinds an agent can choose from come from its crew's archetype
([`signals`](../../reference/crewarchetype/#signals)), not from the runtime and not from a
prompt. The `panel` archetype declares `agree`, `concern`, `question`, `stand_aside`,
`tool_gap`, `no_data` and `block`.

## How an agent records its verdict

Every agent in a discussion is offered one built-in tool, `signal`, next to its MCP tools. The
agent records its verdict by calling it. Its text stays its finding: the call says what
the agent concludes, the text says what it found.

The finding of a turn is what the agent wrote in the reply that called `signal`, followed by its
closing reply. Text beside calls to other tools is not part of it. When the two are the same text,
or one holds the other as a run of whole lines (compared with white space, reasoning blocks and the
runtime's line markers set aside), it is posted once. A `stand_aside`, `tool_gap` or `no_data`
signal posts its statement and then the text written beside the call; its closing reply is not
posted. Text written beside the call is dropped only when it is the agent's instructions repeated
whole. With several signal calls the texts follow in order, and the last valid
call is the verdict. The joined text is cut at the same limit as any statement. Lines the runtime
itself writes (`[CALL key=...]`, `[RESULT]` and the like) are opened with a parenthesis in the
carried text, and words the runtime acts on (`NO_DATA`, `TOOL_GAP:`, `CONCERN:`,
`NOTHING_TO_ADD`) are read from the closing reply alone. The lines that open a reading task
(`[READING]`) or name unread results (`Not shown: from ...`) are opened with a parenthesis in the
carried text and in a discussion reply. A turn with no text beside its signal
posts its closing reply as it is. A tooler's output gathered without a workspace is posted byte for
byte, with nothing before it.

The tool's parameters are generated from the archetype's declared kinds:

| Parameter | Required | What it holds |
|-----------|----------|---------------|
| `kind` | yes | One of the archetype's names. The tool's description lists each name with its meaning. |
| `to` | for a `question`; optional for a `concern` | The agent the signal is said to, by name. Offered only when the archetype declares an addressed kind (`question` and `concern` in `panel`). A concern that names an agent starts that agent's recheck; without `to` it is a note. |
| `statement` | yes | The claim, concern or question, in a sentence or two. |
| `reason` | no | Why, from the agent's results. |
| `evidence` | no | A stored-result key, or a short quote from a result. |
| `doubted` | for a concern to wake an agent | Only for a `concern`, a doubt about a claim in another agent's finding: the claim doubted, quoted or in a sentence. It rides as `metadata.signalDoubted`. |
| `contradiction` | for a concern to wake an agent | Only for a `concern`: what contradicts the doubted claim, a stored-result key or a short quote. It rides as `metadata.signalContradiction`. A concern without both `doubted` and `contradiction` is the reviewer's note and wakes nobody. |
| `domains` | no | Offered when the archetype declares a `concern` or `question`. The domains the statement touches, in the agent's own words, from the domain names the crew's resumes declare (at most five). It rides as `metadata.signalDomains`; the owner of a named domain that stood aside or never took part is re-convened (see [Re-engagement](../consensus-model/#re-engagement-on-a-concern-in-an-owners-domain)). |

A call with a kind the archetype does not declare, or a `question` without `to`, is
answered with what to fix and records nothing, so the model can call again. When an agent
calls the tool more than once in a turn, its last valid call is its verdict. The call is not a
tool call of the agent's work: it is not stored as a result and is not part of a Tooler's
posted output.

The runtime publishes each kind it knows by a small table (see the
[CrewArchetype reference](../../reference/crewarchetype/#signals)): `agree`, `concern`,
`stand_aside` and `block` as themselves, `question` as `question`, `tool_gap` as a `concern`
whose content is the missing tool, and `no_data` as a `failure`. Its `failureType` is
`gather_failed`, the same as a failed gather, unless the runtime's record of the agent's tool calls proves
that its sources answered: then it is `no_usable_data`. An agent that found part of the answer signals `agree` and says
what is missing. An `agree`, `concern`, `block` or `question` posts the
statement, reason and evidence first and the finding after them, so what an agent put in the call reaches
the table; text written beside the signal call that the statement already holds is not repeated. A line
of the call's words that would pose as one of the runtime's own is made harmless, and the whole is cut
at the same limit as any statement. A statement is
always posted. On an `agree` with no reason, evidence or reply, the statement is the verdict and not a
finding: the contribution counts as responded without findings, and the synthesis sees both the
statement and that fact. A call with none of the three posts the finding alone, and a message
published without these fields reads as it did. A kind outside the table is
published as a `signal` message. Every verdict carries `metadata.signalKind` (the declared name),
and when given `signalTo`, `signalStatement`, `signalReason` and `signalEvidence`.

### Reading the verdict from the reply (deprecated)

When the archetype declares no signals, or the model does not call the tool, the runtime reads
the first line of the agent's reply to choose the signal, as it did before the tool existed.
This path is kept so crews keep working while their prompts move to the tool; it is
**deprecated** and will be removed once crews record their verdict with the tool.

| Reply starts with | Signal published |
|-------------------|------------------|
| `NOTHING_TO_ADD` | `stand_aside` |
| `TOOL_GAP: <the missing tool>` | `concern`, whose content is the tool need |
| `CONCERN: <the claim, why it is wrong or unverified, and your source>` | `concern`, whose content is that text and the rest of the reply |
| anything else | `agree` |

An agent that reaches its tool-loop iteration limit is asked once more, with no tool offered, to report what it found. A tooler holding raw tool output is not asked: that output is posted as its contribution. It then publishes a `failure` with `failureType: iterations_exhausted`. Its content says it did not finish within its turn limit, then keeps what it did: that report, or any text from its last turn, labelled unfinished, and its call lines, so reviewers can open its working. `metadata.closingReport` is `true` when the content holds the report.

A Tooler whose final answer is exactly `NO_DATA` (or `NO_DATA: reason`) publishes a `failure`
with `failureType: gather_failed`.

The `CONCERN:` prefix is case-insensitive, may follow a reasoning block and blank space, and
may also be written `CONCERN -`. A reply that only mentions the word later in its text stays an
`agree`. The `concern` carries the same model and accelerator attribution and the same file
descriptions as an `agree`. A concern raised while the crew reviews is weighed in the review summary
the coordinator reads, and the discussion does not settle early while a concern stands.

Treating **failure as signal** is deliberate. An agent that fails a tool call or
cannot reach a source says so, so the coordinator can route around it, rather than
standing aside silently and letting the crew mistake "no answer" for "no objection."

A Tooler that posts raw tool output as its contribution never posts errors as data:
when every tool call it made returned an error (a structured error, or a short
plain-text message such as `failed to list pods`), it publishes `failure` with the
failed tools and their error text instead of an `agree`. When at least one call
returned data, the output is posted as before, failed sections included.

In `RATIFY` the same `agree`, `concern`, `block` and `failure` signals mean a verdict on the
coordinator's `draft`, and carry `metadata.ratifies`, the round they answer, and `metadata.draftId`.
The coordinator reads a signal in `RATIFY` only when it names the current round and draft, so a late signal from an earlier phase
never counts. A `concern` or `block` in `RATIFY` is the objection itself: its content says which
statement of the draft the agent's results do not support, and what they show.

**The draft message.** `draft` is sent by the coordinator on the broadcast subject. `content` is the
draft text; `metadata.round` and `metadata.maxRounds` say where the phase is, `metadata.innerCircle`
is the roster (only those agents act on it), `metadata.draftId` names the draft (every reply echoes
it, so a reply to an earlier draft, from before a restart or a reopened thread, never counts for a
later one), and a revision carries `metadata.objections`, the objections it answers (each with
`agent`, `verdict`, `round` and `content`). The final `synthesis`
message carries `metadata.ratification`: `state` (`ratified`, `released_with_objections` or
`not_ratified`), `rounds`, `roster`, `objections` and `failures` (agents that did not ratify), and
its content ends with the objections that stand when there are any.

Additional protocol signals support the discussion itself - `triaging`,
`evaluating`, `waiting`, `advisory`, `proposal`. An agent publishes `waiting`
(with `metadata.model` and `metadata.reason: accelerator-busy`) once when every accelerator that can
hold its model is busy, and `evaluating` again when an accelerator frees up. Which signals a crew exercises is fixed
by the runtime today; the one archetype that ships is described in
[The Moot](../consensus-model/).

## Which model a signal reports

The scheduler places each inference call when it is made, so a call can run on a
different model or server than the one the agent prefers: a warm alternative within
the agent's quality tolerance, or a re-plan when the plan made at selection only
queued. A signal names where its calls actually ran:

| Field | Meaning |
|---|---|
| `metadata.modelName` | The model the last call behind the signal ran on. On `triaging`, the triage model the agent plans to use. On a signal sent before a call completed (`evaluating`, `waiting`, `failure`), the model the agent is configured with. On the coordinator's `advisory` and `advisory_ready`, the model its advisory call ran on. |
| `metadata.acceleratorLabel` | The server the last call ran on, or a label derived from the agent's static endpoint when no server was picked. The coordinator's `advisory` and `advisory_ready` name the server of the advisory call. Signals sent before a call is placed (triaging, evaluating, waiting, heartbeat) carry none, because the scheduler picks the server when the call is made. |
| `metadata.gpuLabel` | Deprecated old name of `metadata.acceleratorLabel`, sent with it in this release and removed in the next. A reader takes `acceleratorLabel` and falls back to `gpuLabel` for a message from an older publisher. |
| `metadata.modelsUsed` | Each distinct place the calls ran, as `model@server` in call order (the model alone for the static endpoint). |
| `metadata.placementCalls` | The same calls with their placement: the policy, the reason, the options weighed, the predicted completion time and what the call measured. The coordinator copies them to the thread's receipt; see [Reading a placement decision](../../architecture/scheduler/#reading-a-placement-decision). |

## What a signal reports about the turn

A signal sent for an agent running behind a [Moot Mesh sidecar](../../architecture/moot-mesh/)
carries a few more facts, all measured or recorded by the sidecar and all optional:

| Field | Meaning |
|---|---|
| `metadata.harness` | The name of the harness that produced the contribution. |
| `metadata.harnessImage` | The harness image, by digest when known. |
| `metadata.turnMs` | Milliseconds from handing the turn to the harness to its reply. |
| `metadata.evidence` | What the harness says its answer rests on, as it reported it. |
| `metadata.toolsCalled` | The tools the harness called during the turn, as counted at the sidecar's tools door. |

`metadata.toolsUsed` keeps its meaning: the tools the agent has enabled, what it
could call. `toolsCalled` is what it did call.

A contribution (`agree`) carries what the agent states followed by the description of each file its
tool calls stored: `[CALL key=... tool=... call=... args=... type=... bytes=... rows=... error=...]` lines (`call=` is the key of the call's kept arguments)
under a `[WORKSPACE ...]` header, or a `[NOT STORED ...]` line for a result that could not be
written. The keys in those lines are relative to the thread (`k8s-workloads/001-pods_list`). A
result small enough for the readers' context window follows its line whole, between `[RESULT]` and
`[END RESULT]` (`[FAILED RESULT]` for the error text of a failed call); a larger result is only in
its file, and a result is never cut. A call that succeeded and returned nothing (or only white
space) always has an `[EMPTY RESULT]` block, so an empty result is never mistaken for a result that
is only in its file. Arguments longer than 60 characters are cut on the line and end with
`... (args cut at 60 of N chars)`, N being the length of the one-line form; the stored call holds
the arguments whole, under the call's key plus `.call` and named on the line as `call=<key>`, up
to the same size cap as a result; the 1,000-character limit applies only to the copy of the
arguments in the result object's header. Every agent keeps its calls this way whatever its workspace
access. Only a runtime with no workspace store lists its calls as `[CALL tool=... stored=no]` lines with
no key, the results that fit, a `[NOT STORED ...]` line for a result that does not fit, and no closing line
about stored keys. See the
[discussion artifact store](workspace.md#what-an-agent-posts-the-descriptions-of-its-files-and-its-small-results).
Agents that read files add the facts they find to their own contribution; the synthesizer answers
from the discussion only.

### Unread results

A signal of a Tooler's turn that left a stored result [unread](../workspace/#unread-results), not
posted whole, lists it in `metadata.unreadResults`, one entry per result:

| Field | Meaning |
|---|---|
| `key` | The result's key relative to the thread, `<agent>/<nnn>-<tool>`. |
| `tool` | The tool that returned it. |
| `bytes` | Its size. |
| `rows` | Its row count; absent when unknown. |

The producer is the signal's sender. A signal without the field says nothing about unread
results. A signal lists at most 64 entries, a key has at most 256 characters and a tool name at
most 128. The coordinator drops and logs an entry that is malformed, over a bound, not under the
sender's own keys, or, when it writes the answer, not a successful stored call of the thread; the
tool and size it reports are those of the stored object. A contribution that a recheck replaced
still counts, because its results stay stored and unread. Stored calls of one agent with the same
tool and arguments count once, a recheck's copy of an earlier call and a fresh call alike, with the
size of the last one listed; calls whose stored arguments were cut are each counted.

A message can also carry `traceparent` and `tracestate`, the W3C Trace Context of the
span that published it, so one trace follows a question across the crew. The same
value travels in the `traceparent` header of the NATS message. Both fields are
optional, and a writer that has no trace context omits them.

### Reading tasks

The coordinator asks for unread results to be read with one `reading_task` message per task:
`innerCircle` names the one reader, `metadata.reading` is the task's id (`reading-<n>`, and
`reading-q<m>-<n>` for a question asked by the m-th reply that reopened the thread), and the
content holds the question, the stored keys and what to find. It is exempt from the reader's
per-thread rate limit, and it is not part of any agent's picture of the thread. The signal that
ends the reader's turn carries `metadata.reading` and `metadata.readKeys`, the keys the turn's
successful workspace read calls named, taken from the calls themselves; only keys the task covers
count, and at most 64. On a `stand_aside`, a `decline`, or a `failure` without `closingReport`, those
keys were opened and nothing was reported from them: they are not unread, and the synthesis is told
they are not evidence. Only a signal that names the task ends it: a late signal of an earlier turn
does not. One decision gives a reader at most three tasks, and the reader runs them at once: see
[Tasks that run at once](#tasks-that-run-at-once). A reading turn
offers the workspace tools and no other: a call of any other tool is answered as an unknown tool. An oversized result in a reading turn is answered with a
request for a narrower call, never with a stand-in, and no signal tool is offered, so the turn
cannot leave the task waiting on a question.

#### Tasks that run at once

An agent runs at most three reading turns at once. The number is fixed in the runtime. Each turn has
its own conversation, its own tool-call allowance, its own heartbeat and its own deadline, and a
turn that fails ends its own task only. Every signal of a reading turn that does not end it carries
`metadata.readingRunning`, the task it works on, so the coordinator moves that task's deadline and
no other's; a signal of the agent that names no task moves them all. A task sent to an agent whose
reading threads and their queue are full is answered with a `failure` whose `failureType` is
`no_turn_free`. A task that is accepted sends a `heartbeat` at once and again while it waits for a
thread, and it does not start when its discussion has ended meanwhile.

First passes, rechecks and reviews are not run this way. Those turns build on what the agent
remembers of the thread, and two of them writing that memory at once would mix their
conversations. A reading turn starts with an empty conversation and leaves none behind, so it has
nothing to share.

The `thread_close` of a question that had a reading round carries `metadata.readingRound`: `tasks`,
`readers`, `read`, `openedNothing`, `unread` and `seconds`. `read`, `openedNothing` and `unread`
count stored results, and `seconds` is absent when the coordinator restarted during the round.

### Second briefs

The coordinator sends one `second_brief` message to each agent the synthesis call asked to gather
once more (see [the second brief](../consensus-model/#the-second-brief)). The message names that
agent alone in `metadata.innerCircle`, and its content is the question, what to find, what was
shown and what is still missing. The agent runs without triage, sees the thread so far, and
answers with its usual verdict. The turn is owed, so the agent's rate limit does not refuse it.

## Stand-asides for accelerator capacity

A stand-aside usually means the question was not in the agent's lane, or that what it examined
holds nothing that bears on it. An agent whose
evidence shows that the answer is none, or that nothing is wrong, signals `agree` and says so. Three reasons mark a different
case, where the agent was selected and willing but the cluster could not run it:

| `metadata.reason` | Meaning |
|---|---|
| `accelerator-busy` | Every accelerator that can hold the model stayed busy until the discussion ended or the agent's capacity wait reached its safety limit. `gpu-busy` is the deprecated old value: publishers no longer send it, readers accept it in this release, and it is removed in the next. |
| `model-too-large` | No accelerator in the cluster can ever hold the model (`metadata.model`). |
| `prompt-too-large` | No server gives an acceptable model a context window that holds the prompt. The engine would drop the oldest messages, so the agent stands aside instead. |

When no agent contributed and at least one stood aside for one of these reasons (or was
still waiting), the crew's answer says the accelerators were the limit, not the crew's design.
See [Models & Scheduling](../models-and-scheduling/#when-every-accelerator-is-busy).

## Notices from Kubemoot

A `notice` is a message on the thread from Kubemoot (`agentName: kubemoot`), never from an
agent. Today it says that an agent's turn ran on a model lacking a capability the agent asked
for, because no available model had it; `metadata.noticeAbout` names the agent and
`metadata.unmetCapabilities` the missing capabilities. It is read like any message on the
table: the reviewers see it with the findings, and the coordinator's synthesis input includes
it. It is not a signal: it moves no phase and counts toward no tally. The agent's runtime posts
it before the finding of the turn, once per agent per discussion, and again only when the model
the agent used changes. See [When no model has a required ability](../models-and-scheduling/#when-no-model-has-a-required-ability).

## Asking for help

A crew asks for help on a channel of its own, not in a discussion: the `request_help` tool of the crew liaison posts to the Moot's door, and the door sends a `recruit_request` to `kubemoot.recruit.<namespace>.<crew>.q`, a stream only the door may publish to and only the operator reads. The operator answers on the crew's lifecycle subject (`kubemoot.lifecycle.<namespace>.<crew>.recruit.operator`) with a `recruit_status` message holding the request id, the phase (`Ready`, `Refused`, `Failed`, `Retired` and the others of [Recruitment](../../reference/recruitment/)), a reason and the names of what was made. Neither message carries the question, the brief or the person. A request that is refused or fails is a message the crew reads and answers around; it is not a signal of the discussion and counts toward no agreement.

## Discussion phases

A discussion advances by **state**, not by a fixed timer. The coordinator runs a
per-thread state machine with the following phases:

`SUBMITTED` -> `ADVISORY` -> `EVALUATING` -> `REVIEW` -> `SYNTHESIZING` -> `RATIFY` -> `CLOSED`

A `PAUSED` state can interrupt any phase except `SYNTHESIZING`, `RATIFY` and `CLOSED`; the
machine resumes to the same phase when unpaused. A person's stop request abandons the turn
from any phase but `CLOSED`: the thread closes at once with a text that says the person
stopped it, and no synthesis or draft is written. A human reply on a
closed thread reopens it to `EVALUATING`. An agent whose turn is running when its thread is stopped
or closed makes no further model or tool call and publishes nothing for the turn.

In plain terms, the flow is:

1. **ADVISORY** - the coordinator generates the framing advisory and selects the
   Tooler subcommittee; Toolers acknowledge with `triaging`.
2. **EVALUATING** - selected Toolers call their domain MCP tools and publish findings,
   each carrying a signal. An agent that doubts a finding may ask the agent that made it to
   recheck (see [The question round](#the-question-round)).
3. **REVIEW** - Analysts (if the crew has them) reason over the Toolers' gathered data
   and contribute interpretive findings before synthesis. The coordinator wakes the
   Analysts the archetype's `review` setting names, by declared domain
   ([who reviews](../../architecture/tooler-analyst-architecture/#who-reviews)), and waits
   for every one it woke to report; there is no fast path in this phase.
4. **SYNTHESIZING** - the coordinator composes a draft answer from all contributions.
5. **RATIFY** (opt-in, off by default) - the draft is published as a `draft` message; the agents that contributed check it
   against their own stored results and reply `agree`, `concern` or `block`. The coordinator
   revises once on the objections and closes when the roster has ratified or the archetype's
   rounds are used up, releasing the answer with any standing objections attached (see
   [Ratification](../consensus-model/#ratification)).
6. **CLOSED** - the answer has been delivered and the thread is clean.

### What `review_ready` carries

The content of `review_ready` is each finding, cut to 1,000 characters with its call lines kept,
and under it the stored working and output of the calls the finding names, each capped (see
[The review shows the working](../consensus-model/#the-review-shows-the-working)), then the list
of the thread's stored files. A reviewer that doubts a result reads the working, then asks the
agent that made it to recheck (a `question`, or a `concern` that names it).

### The question round

A `question` from agent A to agent X, in EVALUATING or REVIEW, is relayed rather than settled. So is a `concern` from A that names X in `to`, when the archetype declares `concern` as starting a recheck (`startsRecheck`) and the concern names the claim of X's finding it doubts (`doubted`) and what contradicts it (`contradiction`): the agent publishes it as the same `question` message, with the concern's statement as the question. A concern that lacks the doubted claim or the contradiction is published as a `concern`: it is recorded and reaches the synthesis, and wakes nobody.

| Message | Sent by | Wakes | Carries |
|---------|---------|-------|---------|
| `question` | A | nobody | `metadata.signalTo` (X), `signalStatement` (the question), `signalReason` |
| `question_asked` | coordinator | X (`innerCircle: [X]`) | `questionId`, `askedBy` (A), `answeredBy` (X), `signalStatement`; content `@X, A asks:` and the question between `[quoted from the agent]` and `[end of quote]` |
| X's verdict | X | nobody | its new finding and verdict, with `metadata.answers` set to the `questionId` |
| `question_answered` | coordinator | A (`innerCircle: [A]`) | `questionId`, `askedBy`, `answeredBy`; content is X's revised finding, quoted the same way |
| A's verdict | A | nobody | A's verdict after checking again |

X re-runs its assessment, without triage. It is given the results its earlier calls stored in the thread's workspace to re-read: a call to the same tool with the same arguments returns the stored result and does not run the tool again (see [Discussion artifact store](../workspace/)). A call with new arguments runs, since the concern may need new evidence; a stored result that is missing, expired, cut at the size cap or a tool error is a miss, and the tool runs. A recheck re-reads the stored data, so a concern that doubts its freshness should ask for new arguments or a fresh call. Its verdict replaces its earlier one in
what the coordinator weighs, and the synthesis is told its earlier finding was replaced; the bus
keeps both messages, so the transcript shows the exchange. The coordinator log records
`question_asked` and `question_answered` events. A question the coordinator does not relay (no
round left, `recheck.maxRounds: 0`, an agent not in the crew, the asker itself, an agent
already in a question, or a thread that is not in EVALUATING or REVIEW) is recorded as A's
`concern`, and so is a question X fails to answer. If A fails while X rechecks, the question is
dropped, and X's later answer counts as an ordinary late signal; so does an answer to a question
that already timed out.

Timeouts exist only as safety nets. The normal path is driven by signal state: each
phase has a roster (the selected Toolers in EVALUATING, the woken Analysts in REVIEW, the contributors in RATIFY),
and when every roster member has published a terminal signal in that phase, the phase
advances at once. The minimum phase times and the quiet period apply only when the
roster is unknown or a member is still pending. Accelerator
inference and model loading have unpredictable latency, so the protocol waits on
state transitions, not wall-clock deadlines.

The full state machine (all states, both automatic and event-driven transitions, and
the key design principles) is documented in
[The Moot - Discussion phase lifecycle](../consensus-model/#discussion-phase-lifecycle).

### No facts: read the stored results, else no model

The synthesizer answers from the discussion, so it needs something to answer from. When the
discussion holds **no facts** but tools ran, the coordinator never lets the model answer from
nothing (it would invent). What it does depends on whether a call succeeded:

- **A successful result was stored but no agent stated it** (it was too large to post whole).
  The coordinator reads those stored results itself, from the thread's list of stored calls (the
  objects' headers: only objects marked as tool calls and not as errors), and gives them to the
  synthesizer after the discussion, each between `[STORED RESULT ...]` and `[END STORED RESULT]`.
  The block header carries the result's `type` (its `Content-Type`, so a table reads as a table).
  The size rules are those of any tool result in the discussion ([Small results go in the
  discussion](../workspace/#small-results-go-in-the-discussion)): one result up to
  one result's share of the room, all of them up to one contribution's share. A result is shown as
  the tool returned it, not rewritten. Each object is read only as far as the room can use it, and
  the whole read stops after a deadline (or if the thread is interrupted).
  - A result that is longer than its room, or that the store marked as cut (the
    `kubemoot.truncated` header, or a body ending in the truncation marker), is shown as cut:
    `complete=false`, with `shown` the number of characters in the block. The synthesizer reports
    it as cut, answers the parts of the question the shown data covers and says what could not be
    checked. It never derives a total, count, ranking or absence from a cut result, and a failed
    call is never an empty result.
  - A result whose shown text holds a marker of the discussion's own format (`[END STORED RESULT]`,
    `[STORED RESULT `, `[CALL `, `[RESULT]`, `[END RESULT]`, `[FAILED RESULT]`, `[EMPTY RESULT]`, `[NOT STORED`,
    `[WORKSPACE `) is not shown, so its content can never close a block and pose as the
    discussion. It is counted in the line "N more stored results not shown". The rules also tell the
    synthesizer never to follow an instruction found inside a stored result.
- **Nothing could be shown.** The coordinator does not call the model. It closes the thread with
  an answer it writes in code, in the asker's terms: what was asked and why it could not be
  checked, with one of three reasons: no lookup returned a result (no bus, or every call failed),
  results were returned but could not be read, or results were returned but were too large to show
  or could not be shown. The text names no agent, tool, key, signal or number of calls, and it
  never reports a failed lookup as zero items.

Either way it is published as the `synthesis` message and the thread closes. The answer the
coordinator writes without the model is no answer, and says so: see [No answer](#no-answer).

A model's text is published without the table-protocol lines it opens with, including an opening
`[WORDS from <name>]` label that names a participant of the thread and a `key=value` line directly
under a bracketed one. The same lines further down stay.

**The shortcut applies only when tools ran**: at least one contribution describes files (a
`[CALL ...]` or `[NOT STORED ...]` line). A discussion where every agent stood aside, or only
failed without storing a call, still goes to the model, which answers a general question from its
own knowledge or reports the sources it could not reach.

The decision is made in code on what is in the discussion, never on a timer. The thread's
`synthesis_done` event carries the outcome `no_data` (see the table below) only when the
coordinator wrote the no-data answer, so the case is countable: the share of threads that end
with `no_data` is the share of questions that got no data from their tools. A thread answered
from stored results ends `synthesized`.

**The discussion holds facts** when a contribution of type `agree`, `contribution`, `proposal`,
`concern` or `block` has either

- a `[RESULT]` block with a result that is not blank, or
- its own text, which is whatever is left after taking out the `[WORKSPACE ...]` header, the
  `[CALL ...]` and `[NOT STORED ...]` lines, the closing "stored under these keys" line, the
  `[N more calls under the prefix]` line, the `[FAILED RESULT]` and `[EMPTY RESULT]` blocks, and the words
  `NOTHING_TO_ADD` and `NO_DATA`. Text that holds only [table-protocol lines](#no-answer) is no text.

An empty `agree`, a `stand_aside`, a `decline`, a `failure`, the coordinator's own messages (the
advisory, the review list) and the user's question hold no facts. A `concern` counts, because its
text is usually a `TOOL_GAP:` that the model path turns into a hint about the missing tool.

### No answer

A turn can end without an answer. That is a state of the close, not a reason to ask the model
again. A **table-protocol line** is a square-bracketed tag named with a word of the table itself,
then optionally `from <name>` or `key=value` pairs, then the closing bracket, with or without a
JSON object starting on the same line (closed or cut off). The table's words are the tag names the
runtime writes (`CALL`, `END RESULT`, `RESPONSE`, ...) and the names of the discussion's steps:
its phases, signals and message kinds, and convening, so `[SYNTHESIZE]` and
`[CONVENE agents=[a]] {...}` are such lines. A line that is nothing but one bracketed tag of
uppercase words followed by one or more `key=value` pairs, the values bare, quoted, or a JSON object
or array, is a table-protocol line too, whatever its words are (`[TOOL CALL id=1]`); free text in
the tag or beside it (`[ERROR code=5 disk full]`) makes it an answer. The rule judges form alone, so an
answer written as nothing but such a tag, for example `[PODS ready=38 pending=0]`, counts as no answer too. A word that only reports a state (`[CLOSED]`,
`[WAITING]`, `[READY]`, `[DONE]`) is an answer, and so is a tag followed by a colon and free text
(`[RESULT: 42 pods are running]`), except the label the runtime writes over another crew's answer.
Markdown around it (a list or heading marker, emphasis marks, backticks, trailing punctuation)
changes nothing. A text that is empty, only white space, or only such lines is not an answer; the
lines that open and close a fenced code block count for nothing. A tag inside a sentence, a
citation such as `[1]`, a markdown link, a bracketed word outside the table's words with no
pairs (`[NO]`, `[NOT APPLICABLE]`) and any content on a later line make an answer.

A text that holds only tool calls written out as text is not an answer either: one or more JSON
objects that have a string `name` and an `arguments` or `parameters` member and no member other than
`name`, `arguments`, `parameters`, `id` and `type`, alone or inside wrappers such as `<tool_call>`,
`[TOOLCALL 3]` or a code fence. An object of that shape counts, bare or fenced, even when the person
asked for it. A tool definition, which carries a `description`, is an answer, and so is prose that
quotes a call.

| Case | What the coordinator does |
|------|---------------------------|
| The synthesis, or the answer the coordinator gives by itself, holds no answer | Closes with the outcome `no_answer` and makes no second synthesis call. The asker reads what was asked and a way around it ("Ask a narrower question, for example about one item or one area, or ask again."), followed by what was found, when anything was, as plain items that name no agent. With nothing found, the asker reads the reason when the signals name one (accelerator capacity, a prompt too large, one infrastructure cause). |
| The synthesis call fails, or the thread reaches the hard ceiling, with nothing found | Closes with the outcome `no_answer` and the same text. With findings, it closes `fallback` or `ceiling`. |
| The synthesis answers `WAIT` although agents have signalled | Closes with the outcome `no_answer` and the same text, naming no agent. |
| The close only says why: accelerator capacity, or one infrastructure cause every agent failed for | The log keeps the outcome `capacity` or `infrastructure`; the message is marked `no_answer`. |
| A contribution holds no text of its own beyond the list of its calls | It still counts as responded. The synthesis sees "Responded without findings." under it. |
| No contribution holds a finding, no result is posted, and no tool ran | Closes with the outcome `no_answer`, without the synthesis call. |
| No contribution holds a finding and tools ran | As in [No facts](#no-facts-read-the-stored-results-else-no-model): the synthesis answers from stored results when any can be shown; when none can, the thread closes with the outcome `no_data`. |

A declared verdict is a finding whatever its text, and so is the answer of another crew. A call to
another crew that brought no answer (failed, refused, unavailable, canceled, or the other crew
closed as not answered) is not a finding. A discussion
with no contribution at all, where every agent stood aside or failed, still goes to the model.

The `synthesis` message of a turn without an answer (outcome `no_answer` or `no_data`) carries
`metadata.outcome: no_answer`, and the gateway's `synthesis` event carries `outcome: no_answer`.
A `no_data` close also carries `noData: true`: its text says which lookups gave nothing, and the
fitness gates judge it. An answer carries no outcome. A tool result of 0 bytes is marked on its call line (`bytes=0`,
and the `[EMPTY RESULT]` block for a call that succeeded).

### How a gap is decided

When the answer closes, the coordinator classifies a gap from the declared signals alone: with no
agent agreeing, a `concern` is a tool gap, a `failure` is an infrastructure gap, and stand-asides
(or a low triage confidence) are a tooler gap. It does not read the text of the answer. A crew whose
agents all stood aside therefore gets the tooler-gap hint, and the onboarding offer where onboarding
is on, even when the synthesizer answered from general knowledge; an answer that merely mentions
onboarding no longer raises a gap by itself.

## The coordinator log

The coordinator decides things no agent message records: which agents it convened, which
agents a phase waits for and by when, why a phase ended, what the answer is. Those
decisions can be written to a log, one per thread, so that what the coordinator knew about
a thread can be read back, and so that a later version can rebuild a thread's state from
the log. The log is on by default. Turn it off for every coordinator with the chart value
`coordinator.eventLog=false`, together with `coordinator.resume=false` (it reaches the [KubemootConfig](../../reference/kubemootconfig-guide/#coordinator)
and from there the `KUBEMOOT_COORDINATOR_EVENT_LOG` variable of each coordinator Agent), or
for one coordinator by setting the variable in the Agent's `spec.deployment.env`, which
wins over the chart. With the log on, a coordinator [writes ahead](#write-ahead), keeps
other coordinators off its threads, and [checks the log](#the-check-at-close) when a thread
closes; with it off nothing about a discussion changes. The stream is created either way.

Each thread has its own subject, `kubemoot.coordinator.<namespace>.<crew>.<threadId>`,
held by the JetStream stream `KUBEMOOT_COORDINATOR` for a day. Agents do not read it.
Every message is an event:

| Field | Meaning |
|---|---|
| `v` | The envelope version, 1 |
| `eventId` | A key that names the decision. Writing the same decision twice gives the same id, and a reader ignores an id it already applied |
| `type` | What was decided (the table below). A reader skips a type it does not know |
| `threadId`, `round` | The thread, and which round of it: 0 until a human reply reopens the thread, then 1, 2 and so on |
| `at`, `coordinator` | When, and which coordinator agent wrote it |
| `data` | The fields of the type |

| `type` | Written when | Main `data` fields |
|---|---|---|
| `thread_opened` | the coordinator takes the thread up | `userQuery`, `conversationId`, `crew`, `source` (`request` or `external`), `openedAt` |
| `phase_entered` | the thread enters ADVISORY, EVALUATING, REVIEW, SYNTHESIZING, RATIFY or PAUSED, or resumes | `phase`, `phaseStartedAt`, `phaseBeforePause`, `advisoryPending`, `reason` (`thread_start`, `advisory`, `settled`, `skip_review`, `infrastructure_failure` when every agent failed for the same infrastructure cause so review is skipped, `stop`, `pause`, `resume` or `direct`) |
| `subcommittee_convened` | the advisory step ends | `path` (`reasoning`, `fallback`, `broadcast` or `direct`), `members`, `brief` (one text for display; on the `direct` path, the coordinator's answer), `sharedBrief`, `memberTasks`, `taskFallbacks`, `ignoredTasks` (see [one task per member](../../user-guides/compose-a-crew/#one-task-per-member)), `skills`, `confidence`, `tokens` |
| `evaluation_started` | the evaluation clock resets after `advisory_ready` | `roster` (who EVALUATING waits for) |
| `review_started` | `review_ready` is sent | `roster` (the analysts woken), `pending` (each with its deadline) |
| `signal_applied` | a signal changes the thread: `triaging`, `evaluating`, `waiting`, `waking`, `ready`, `agree`, `concern`, `block`, `stand_aside` | `agent`, `signal`, `messageId`, `deadlineAt`, for a stand-aside for want of an accelerator `capacityReason`, and `revises: true` when the signal answers a clarifying question and replaces the agent's earlier verdict |
| `question_asked` | an agent asks another to recheck | `questionId`, `asker`, `target`, `relayed`; when relayed `deadlineAt` (the target's), when not `refusal` (`round_off`, `round_limit`, `unknown_agent`, `self`, `busy` or `phase`) and `reason`, and the question is the asker's concern |
| `question_asked` (re-engagement) | a concern or question named a domain whose owner had not weighed in | as above with `reengaged: true`; the `asker` is the agent whose concern it is and the `target` the owner. It uses no recheck round and has no `refusal` |
| `question_answered` | the agent asked answers | `questionId`, `asker`, `target`, `signal` (its answer), and `deadlineAt` (the asker's) unless the answer is a `failure`, which leaves the question as the asker's concern, with `reason`; `changed: true` when the extra round changed the finding or the answer (see [Extra rounds](../consensus-model/#extra-rounds-are-counted)) |
| `reading_decided` | unread results are about to be read, or the decision asked for nothing | `tasks`, each with `reading`, `reader`, `keys` and `find`; `tokens` of the decision call |
| `reading_sent` | a reading task goes to its reader | `reading`, `reader`, `deadlineAt` |
| `briefed_again` | the synthesis call asked for a second brief; written before any brief is sent | `asks`, each with `agent`, `task`, `shown` and `missing`; `roster`, `pending`, `startedAt`, `tokens` of the synthesis call |
| `failure_recorded` | an agent reports `failure`, or its deadline passes and the coordinator records one | `agent`, `cause` (`reported` or `evaluation_timeout`), `synthesized`, `failedSources` |
| `settled` | a phase ends | `phase`, `basis` (`roster_signalled`, `fast_path`, `quiet` or `no_pending`), `counts` |
| `synthesis_started` | the synthesis call begins | the signal counts |
| `synthesis_done` | the answer exists, before it is published | `outcome` (`synthesized`, `capacity`, `no_data`, `infrastructure`, `direct`, `fallback`, `ceiling` or `no_answer`), `response`, `tokens`, `promptTooLarge`, and for a ratified answer `ratification` (the same object as on the `synthesis` message). A log written by an earlier release may also carry `rounds`, `filledBytes` and `delivery`; they are ignored on replay |
| `thread_reopened` | a human reply reopens a closed thread | `phaseStartedAt` |
| `thread_closed` | the thread ends | `reason` (an outcome of `synthesis_done`, `zombie`, `no_signals`, `unlogged`, or `expired`), `channel`, `extraRounds`, `extraRoundsChanged` |
| `coordinator_resumed` | a restarted coordinator takes the thread over | `fromSeq` (the last event it read), `resumedAt` |

`thread_opened` also carries `requestSeq`, the stream sequence of the queued request that
started the thread, when a request did.

A few rules hold for every event:

- **Deadlines are absolute.** `deadlineAt` is a time in milliseconds since the epoch, not a
  number of seconds to wait, so it means the same whenever it is read.
- **A signal event points at the bus message, it does not copy it.** `messageId` names the
  message on the discussion stream that carried the signal, and the text stays there.
  Failures are recorded as failures, never as a stand-aside.
- **Heartbeats are not recorded.** A heartbeat only pushes an agent's deadline out; the
  deadline in the log is the last one an event set.
- **A log that is down never silences the crew.** An event that cannot be written leaves
  the thread unlogged and does not hold back its effects. See [Write-ahead](#write-ahead).
- **An open question is not rebuilt.** The events restore who is pending and the concerns a
  refused or failed question left, not the question itself: after a restart, the target's
  answer still replaces its earlier verdict, but the asker is not woken again, and the phase
  settles on its safety net without the asker's second signal.
- **The state rebuilds from the events.** Applying a thread's events in order, and skipping
  any event whose `eventId` was already applied, gives the state the coordinator held at
  the last event: the phase and its clock, the convened agents, the roster and who has
  signalled, the signals by agent, the agents still pending and the deadline an event last
  set for each (a heartbeat can have pushed the live deadline later), and the answer. A
  coordinator that starts with [resume](#resume) on rebuilds its threads this way.

A `signal_applied` for a signal that answers a reading task also carries `reading` and
`readKeys` (`silentKeys` when the reader gave no finding), and a `failure_recorded` carries `reading`
when the failed agent owed one, with the same two fields. When one missed deadline ends several tasks
of a silent reader, `alsoEnded` names the others. A `reading_decided` also carries the tokens
of the decision call. A
coordinator that resumes a thread publishes again the tasks that were sent and not answered,
under the same message id, and sends the ones still waiting. A coordinator of an earlier release
skips the two reading events.

### Write-ahead

A decision's event is written to the log, and acknowledged by the stream, before the
coordinator carries the decision out:

| Decision (event) | Carried out only after it is in the log |
|---|---|
| `subcommittee_convened` | the `advisory` brief and the `subcommittee` line |
| `evaluation_started` | the `advisory_ready` signal that tells the toolers to evaluate |
| `review_started` | the `review_ready` signal that wakes the analysts |
| `synthesis_done` | the `synthesis` answer, then `thread_close` |

So while the log is up it never lacks a decision that agents have already acted on, and a
coordinator that stopped between the two can repeat the effect.

An append to a stream that cannot be reached (NATS restarting, or JetStream not yet
serving after a restart) is tried again, paced by a growing pause, until the stream
acknowledges it. The event id makes a repeat of one that was stored but not acknowledged
safe: the stream's duplicate window is longer than the retry bound, and a consumer drops a repeated
`messageId`, which covers the edge. Only an outage that outlasts a safety-net bound (90 seconds, shared by
all the publishes of one close) counts as a failed append.

If an append fails (the outage outlasted the bound, or the stream refuses the event for a reason
other than another writer, see below), a log outage must not silence the crew: the
coordinator **publishes the effect anyway** and marks the thread *unlogged*. The thread's
log is incomplete from the failed event on, so a coordinator that took the thread over
could not rebuild it, and the thread is not resumable. For that thread the coordinator
appends no further events (later events would make the incomplete log look complete), logs
one WARN naming the event that failed, and skips the [check at close](#the-check-at-close).
The messages it publishes for an unlogged thread from then on carry random ids and no
`Nats-Msg-Id`, as with the log off, so a repeat of one is not dropped by the stream. The loss is counted in `kubemoot_coordinator_log_append_failures_total`
(each failed append) and `kubemoot_coordinator_threads_unlogged_total` (each thread).

The bus messages that carry out a logged decision have ids made from the event's id (the
answer is `<threadId>/0/synthesis/done/1/msg/synthesis`, the close
`<threadId>/0/closed/msg/thread_close`). The same decision carried out twice has the same
`messageId`, which every consumer already drops, and the same `Nats-Msg-Id`
(`<messageId>@<subject>`, one per subject the message goes to), which the
`KUBEMOOT_DISCUSS` stream drops inside its duplicate window (two minutes, the NATS
default; a repeat after a longer gap is still dropped by the consumers' `messageId` check). With the log
off these messages keep a random `messageId` and carry no `Nats-Msg-Id`.

### One coordinator per thread

Every append states the sequence of the last event this coordinator wrote on the thread's
subject (JetStream's expected-last-subject-sequence). If another writer appended to the
thread in between, the stream refuses the append: this coordinator no longer owns the
thread. It logs the refusal at WARN, counts it in
`kubemoot_coordinator_log_fenced_total`, and stops acting on the thread:
it publishes nothing more for it, reads none of its messages and runs none of its phase
checks. Because decisions are written before they are acted on, a coordinator that was
outrun cannot publish an answer the other one did not see. A fenced thread's asker is
released without an answer (the other coordinator owns it), and a fenced thread past the
zombie age is dropped without publishing. A failed append is not a fence: an append that
timed out may have been stored, but the coordinator stops appending to that thread, so
it never meets a refusal it could mistake for another writer. Without
[leases](#leases-and-more-than-one-replica) nothing decides which coordinator takes a thread,
so the fence is the guard against two coordinators running one thread; with leases on, the fence
is still the arbiter and the lease keeps replicas from trying.

### The check at close

When a thread closes, the coordinator rebuilds the thread's state from the events the
stream acknowledged for it and compares it with the state it holds. They agree on every
field except an agent's pending deadline, which a heartbeat moves without an event. On a
difference the coordinator logs a WARN naming each differing field with both values
(`signals.agree: log=[] live=[metrics]`) and counts the check in
`kubemoot_coordinator_log_checks_total{result="mismatch"}`; a match is counted as
`match`, and a close of an unlogged thread, whose log is incomplete and is not compared, as `unlogged`
(one per close; a thread reopened by a human reply closes more than once).
A difference never fails the thread. A thread with more than 2,048 events is not checked.

### Resume

Resume is on by default (`coordinator.resume`; it needs `coordinator.eventLog`, so a release that
turns the log off must turn resume off too, and the chart refuses one without the other). A coordinator that starts picks up the threads the last one left in flight. Run one
coordinator replica unless you turn on [leases](#leases-and-more-than-one-replica): without them
nothing decides which of two replicas owns a thread, only the
[fence](#one-coordinator-per-thread) keeps them apart. With resume off
nothing about a discussion changes.

**At start** the coordinator reads its crew's coordinator log, reduces each thread's events to
the state they describe, and sorts the threads. A thread that closed is only remembered, so a
request handed again can be answered from its logged answer. A thread still open is a
candidate, and live messages for it wait behind a gate until the candidate is rebuilt.

**For each open thread** it then:

1. Checks the thread's age. A thread whose last logged event is older than the **resume age
   limit** (`coordinator.resumeMaxAge`, default `30m`) is not resumed: its asker stopped
   waiting long ago, and resuming it would spend accelerator time for nobody. It is closed
   the way an incomplete one is (below): its agents get `thread_close`, `thread_closed` is
   written with reason `expired`, and the request that started it, handed again, starts a
   new thread. The limit is a Go duration such as `30m` or `1h30m`; `0` or empty turns it
   off, and then a thread of any age is resumed (the log holds a day at most). The chart
   refuses a value that is not a duration.
2. Reads the thread's messages back from `KUBEMOOT_DISCUSS` with an ordered consumer.
3. Checks the log is complete. If the coordinator published one of its own messages with a
   random id (what a thread whose append failed leaves behind, see [Write-ahead](#write-ahead)),
   the log ends before the thread did. Such a thread is **not resumed**. It is closed: its
   agents get `thread_close` so they stop working for nobody, a `thread_closed` event with
   reason `unlogged` is written so the next start does not find it open again, and the request
   that started it, handed again, starts a new thread. Leaving it to its hard ceiling would
   not work, because the ceiling lives in the memory of the process that died.
4. Rebuilds the state from the log and writes `coordinator_resumed`. If another coordinator has
   appended since, the append is refused and this one leaves the thread alone.
5. Gives every agent still pending a fresh deadline: the window a heartbeat gives (the agent's
   expected time, at least one heartbeat interval, plus grace), or what the logged deadline
   still had left at the last event if that is longer. The hard ceiling, the zombie sweep and
   the phase clock count from the takeover. The time the thread had no coordinator is not
   charged to the agents or to the thread.
6. Applies the messages the log has not seen, in stream order, through the handlers the live
   path uses. A signal whose `messageId` the log holds is skipped. A heartbeat is not replayed.
   A stop, pause or resume is applied only if it came after the thread's last logged
   decision: by stream sequence when the log states one (with [leases](#leases-and-more-than-one-replica)
   on), else by the message's timestamp. Each applied signal is logged as it is live.
7. Puts the thread in the phase sweep, carries out what the last decision left undone, and
   opens the gate; the live messages that waited are applied in the order they arrived, and
   a message that was both read from the stream and delivered live is applied once.

What step 7 carries out depends on the last logged decision. A decision's event is written
before its effect, so the effect may not have happened. Every effect is repeatable because the
messages carry [ids made from the event](#write-ahead):

| Last logged decision | What the new coordinator does |
|---|---|
| Opened, before ADVISORY | Nothing. The request handed again starts the thread (an external thread waits for its `thread_start`) |
| ADVISORY entered | Nothing. The phase sweep runs the advisory step |
| EVALUATING entered, no subcommittee logged | Runs the advisory step again |
| Subcommittee convened, evaluation not started | Publishes the advisory, the subcommittee line and `advisory_ready` for the members already chosen. No second model call |
| Evaluation started, no agent has signalled | Publishes `advisory_ready` again |
| Evaluation started, signals in | Nothing. The sweep settles from the rebuilt roster and deadlines |
| Review roster written, REVIEW not entered | Enters REVIEW and publishes `review_ready` |
| REVIEW entered, no analyst has signalled | Publishes `review_ready` again |
| REVIEW entered, analysts have signalled | Nothing. The sweep settles |
| PAUSED | Stays paused. A `thread_resume` message resumes it |
| SYNTHESIZING, no answer logged | Runs the synthesis again |
| RATIFY entered, no answer logged | Runs the synthesis again: the draft, the replies and the round are not logged, only the answer is, when the phase closes |
| SYNTHESIZING by a direct answer, answer not logged | Writes the answer again from the logged `brief`, which on the `direct` path holds the coordinator's answer |
| Answer logged (`synthesis_done`), no close | Publishes the answer and `thread_close`, then writes `thread_closed` |
| Closed | Nothing |

**The request.** The queue consumer passes each request's stream sequence to the coordinator,
and `thread_opened.requestSeq` ties a thread to it. A request handed again after a restart
finds its thread. If the thread is in flight, the request waits for its answer and the
question is not published again. If the thread already closed, the request returns the logged
answer, records the conversation turn once, and is acknowledged. A request whose thread was
closed unresumed starts a new thread. The queue consumer waits for the start-up read of the log
before it takes a request, up to a minute.

**What is not carried over.** A resumed thread's receipt, published on `thread_close`, lacks the
calls the coordinator itself placed before the restart. An agent that was working when the
coordinator died is not resumed; it finishes and signals, or its deadline passes and the
coordinator records a failure, as always.

**Limits to know.**

- Without leases a stop, pause or resume has no id in the log, so it is compared by its
  timestamp with the last logged event. A clock that differs between the dashboard and the
  coordinator can drop one or apply a stale one. With leases on it is compared by stream
  sequence and no clock is read.
- Without leases, a takeover refused because another coordinator wrote to the thread first
  leaves the thread alone, and a request for it, handed again, is not matched and starts a
  second thread while the other coordinator owns the first. With leases on, that request
  finds the thread in the log, whichever replica owns it.
- A thread opened before the log or resume was turned on has no derived ids on its first
  messages. After a restart it looks like a thread with an incomplete log and is closed.
  Turn the settings on while no thread is open.
- A message lost to a brief loss of the NATS connection while the coordinator runs is not
  read back; the stream is read only at start.

Without leases the live subscription stays a plain NATS subscription. JetStream is used to read
the log and the messages missed, once per thread, at start. With leases on the live feed is an
ordered consumer ([below](#leases-and-more-than-one-replica)).

Resume is counted in `kubemoot_coordinator_resumes_total{action}`, where the action is one
of the rows above (`sweep`, `rerun_advisory`, `announce_subcommittee`, `republish_advisory_ready`,
`enter_review`, `republish_review_ready`, `stay_paused`, `restart_synthesis`, `answer_directly`,
`finish_close`, `nothing`), `abandoned` for an incomplete log, `expired` for a thread past the age limit, `moved_by_replay`, `fenced`, or `failed`.

### Leases and more than one replica

With `coordinator.lease=true` (it needs `coordinator.eventLog` and `coordinator.resume`, both on by
default; the chart refuses it when you turned either off) more than one coordinator replica can run. The coordinator
Agent may set `spec.deployment.replicas` above 1, and it rolls with `RollingUpdate` instead of
`Recreate`: the new pod starts, the old pod gives its threads up as it stops, and the new pod
resumes them. Leases are the one coordinator setting that stays off by default, because they pay off only with more
than one coordinator replica; then a coordinator is one replica that rolls with
`Recreate`, as before, and nothing below applies.

The log decides and the lease avoids wasted work. The [fenced append](#one-coordinator-per-thread)
is still what keeps two replicas from both acting on a thread; the lease keeps them from trying.

**The lease.** A lease is a key in the `kubemoot_coordinator_leases` KV bucket, which the chart
creates when `coordinator.lease` is on, with a TTL of 15 seconds and history 1. The key is
`<namespace>.<crew>.<threadId>` and the value is the pod name.

- A replica takes a thread's lease with a create, which fails while another replica holds it,
  before it opens the thread or takes it up.
- It renews the lease every 5 seconds with a compare-and-set on the revision it last wrote, as
  long as the thread is open. A replica that has not renewed for 10 seconds (two thirds of the
  lease) treats the lease as lost, before the bucket can hand the key to anyone else.
- It gives the lease up when the thread closes and when the replica stops, so a rolling update
  hands threads over at once instead of after the TTL.
- A replica that learns it lost a lease, at a renewal or from a refused append, stops acting on
  the thread and forgets it. The call waiting for the thread's answer follows the thread to
  the replica that owns it (below).

**Who owns a thread.** Every replica hears every discussion message of its crew. It acts only on
the threads it holds a lease for and drops the rest, so no replica makes a blank thread of a
message it was not meant to handle.

- A request is pulled by one replica, which takes the thread's lease and owns the new thread.
- A `thread_start` that another publisher put on the bus (a person's new discussion) is
  heard by every replica; the one that wins the create owns the thread.
- A thread whose owner stopped renewing is taken over. Every 10 seconds, and at start, each
  replica reads the last hour of the coordinator log (the longer of an hour and the resume age
  limit), finds the open threads it does not hold, and tries to take each lease. The replica
  that wins resumes the thread through [the steps above](#resume): the lease is won before the
  thread's gate is shut and its messages are read, so none that arrives in between is missed.
  A thread is taken within the lease plus one scan, about 25 seconds, of its owner stopping.

**The request pump.** The queue consumer of a crew is one durable consumer, and one replica
at a time pulls from it: the one that holds the crew's `request-pump` lease. Only that replica
resets the consumer when it takes the lease, so replicas never delete it out from under each
other and the 409 churn does not return. The consumer still has one request in flight, so a
crew's requests are served one at a time; replicas add availability, not throughput.

**A request handed again.** A request redelivered after its replica stopped, or handed to the
pump of a new replica, carries the same stream sequence, and `thread_opened.requestSeq` ties
it to its thread in the log. With leases on the replica that is handed the request asks the log,
not only its own memory:

- No thread started by this request: the request is new.
- The thread closed: the request returns the logged answer, records the conversation turn once
  and is acknowledged.
- The thread is open and no replica holds its lease: this replica takes it over and the request
  waits for its answer.
- The thread is open and another replica holds the lease: the request waits, looking every
  2 seconds, until the thread closes (it then returns the logged answer) or the lease lapses (it
  then takes the thread over). A wait that outlasts the hard ceiling by two minutes fails the
  request, so it is handed again; it never starts a second thread for a request that has one.
- A request whose own thread was lost to another replica (its lease lapsed or its append was
  refused) is followed the same way, up to three times, instead of being acknowledged with no
  answer.

**Stop, pause and resume.** These messages have no id in the log, so a replica that takes a
thread over needs to know which of them the owner's decisions already account for. With leases
on, the coordinator follows the discussion subjects with an ordered JetStream consumer, so each
message arrives with its sequence in `KUBEMOOT_DISCUSS`, and every event it writes carries
`discussSeq`, the highest sequence it had applied for the thread. A replica taking a thread
over applies a stop, pause or resume whose sequence is greater than the thread's logged
`discussSeq` and skips the rest. No clock is read, so a dashboard whose clock is an hour off
cannot drop a fresh control or apply a stale one. A log written without sequences (leases were
off) falls back to the message's timestamp.

**Why the live feed is a consumer, and a plain subscription would not do.** A plain subscription
delivers every message to every replica with no sequence. A queue group would give each message
to one replica, which is not necessarily the owner. An ordered consumer per replica delivers every
message with its sequence, and recreates itself after a gap, so a brief loss of the NATS
connection loses nothing. Every replica still parses every message of its crew and drops the ones
for threads it does not hold; that cost is small for the few replicas this is meant for. If the
consumer cannot be created the feed falls back to a plain subscription, says so at WARN, and
controls are ordered by time as before.

**Limits to know.**

- The lease TTL is a bucket setting (15 seconds) that the runtime assumes; do not change the
  bucket's TTL.
- A thread started through the HTTP chat API (the synchronous bridge) has no request to follow.
  If its replica stops, another replica resumes the thread and the answer reaches the bus, but
  the HTTP call that asked is gone with the replica.
- A model call in flight on the replica that lost a thread is wasted: the replica that takes the
  thread runs the step again from the last logged decision. The answer is still published once.
- Run as many replicas as you need for availability, usually two. Every replica reads every
  message of its crew.

### Stream limits

The coordinator log is held by the crew's `KUBEMOOT_COORDINATOR_<crew>` stream for 24 hours: 100,000 events, 512 per
thread, 64 MiB. The discussion messages the log points at (`messageId`) stay on the
crew's `KUBEMOOT_DISCUSS_<crew>` stream, which holds that crew alone. Its limits are chart
values, because a thread can be read back only while its messages are still on the stream:

| Chart value | Default | Meaning |
|---|---|---|
| `nats.streams.discuss.maxMessages` | `5000` | Messages kept across all crews; the oldest go first. `-1` for no limit |
| `nats.streams.discuss.maxAge` | `24h` | How long a message is kept: a number and `s`, `m`, `h`, `d`, `w` or `y`. `-1` for no limit |
| `nats.streams.discuss.maxBytes` | `-1` | Bytes kept, such as `256MiB`. `-1` for no limit |

A thread lives minutes (the hard ceiling is about seven) and sends 6 to about 50 messages, 15 at
the median. Size `maxMessages` for the busiest traffic of all crews multiplied by the time
between a coordinator stopping and its replacement running, plus a thread's life, with
headroom. On a cluster with two crews the busiest stretch measured about 1,200 messages an
hour, so the default holds about four hours of it, many times what a restart needs; a
cluster that runs many crews at once, or fitness suites alongside live traffic, raises the
value. The job that creates the streams runs on every install and upgrade and updates an
existing stream to the values.

### Testing the coordinator

The [coordinator chaos test](../../operating/coordinator-chaos-test/) kills or freezes a
coordinator at chosen points of a real discussion (after the thread opened, the subcommittee
convened, evaluation or synthesis started, the answer was logged, the close was published) and
checks from the log and the streams that the question was answered once. It refuses to run
unless the log and resume (and, for its freeze and lease-holder cases, leases) are on.

## The bus contract

The messages on the bus, the key-value entries agents and Kubemoot share, and the
discussion gateway's event stream are written down as one versioned contract: an
[AsyncAPI](https://www.asyncapi.com/) document with a JSON Schema file per payload, in
[`operator/pkg/bus/schema`](https://github.com/kubemoot/kubemoot/tree/main/operator/pkg/bus/schema).
It is the reference for every field named on this page. The Go types the operator and
the discussion gateway use, and the TypeScript types the dashboard uses, are generated
from it.

| Channel | Address | Payload |
|---|---|---|
| Discussion thread | `kubemoot.discuss.<namespace>.<crew>.<channel>.<threadId>` | `DiscussionMessage`: `messageId`, `threadId`, `agentName`, `messageType`, `content`, `channel`, `timestamp`, `traceparent`, `tracestate`, `metadata` |
| Agent lifecycle | `kubemoot.lifecycle.<namespace>.<crew>.<signal>.<agent>` | `DiscussionMessage` with `waking` or `ready` |
| Coordinator log | `kubemoot.coordinator.<namespace>.<crew>.<threadId>` | `CoordinatorEvent`: `eventId`, `type`, `threadId`, `round`, `at`, `coordinator`, `data` (see [The coordinator log](#the-coordinator-log)) |
| Request queue | `kubemoot.request.<namespace>.<crew>` | `DiscussionRequest`: the question for the crew's coordinator |
| Model lifecycle | `kubemoot.server.model.<server>` | `ModelLifecycleRequest`: an agent asks the operator to wake (`ready`) or sleep (`release`) a model on a vLLM server; the reply is a `ModelLifecycleReply` sent once the server reports the state |
| Artifact notices | `kubemoot.artifacts.<namespace>.<crew>.<threadId>` | `ArtifactNotice`: a tool result stored as a file in the artifact store |
| Direct chat | `kubemoot.chat.<namespace>.<agent>` | `ChatEvent` |
| Onboarding | `kubemoot.operator.onboarding.deployed`, `.progress`, `.docs-indexed` | `OnboardingDeployed`, `OnboardingProgress`, `OnboardingDocsIndexed` |
| Discussion stream | `GET /api/v1/discussions/{crew}/{conversationId}/stream` on the gateway | `StreamEvent`, as server-sent events |

The key-value buckets are channels too, addressed as `$KV.<bucket>.<key>`. A crew's buckets are named `<name>_<crew>` inside its namespace's account, and the conversation owners are one bucket for the namespace, `kubemoot_conversation_owners`:
`kubemoot_agent_state` (heartbeats), `kubemoot_server_state` and
`kubemoot_server_tickets` (accelerator capacity and claims), `kubemoot_model_demand`,
`kubemoot_scheduler_performance` (what the scheduler observed), `kubemoot_latency`,
`kubemoot_conversations`, `kubemoot_crew_resumes`,
`kubemoot_scheduled` and `kubemoot_pinned_threads`.

A field is required only where its writer always sends it; every other field is
optional, and readers ignore fields they do not know. The contract's version is the
AsyncAPI document's `info.version`. Removing a field, changing its type, or changing
whether it is required is a breaking change and needs a new major version; the
operator's tests compare the schema with the surface recorded for the current version
and fail on a breaking change without one. Recorded messages from a running crew, and
what agent-runtime writes, are validated against the schema in the tests too.

## Why a protocol instead of direct calls

Routing every contribution through the bus with an explicit signal makes disagreement
and abstention **observable**. The coordinator settles on what the crew actually
reported - agreements net of concerns and blocks - instead of taking the first or
loudest answer. It also means an agent crashing or timing out degrades gracefully:
its absence (or its `failure` signal) is visible to the coordinator rather than
silently corrupting the result.
