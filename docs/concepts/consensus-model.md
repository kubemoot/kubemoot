---
title: "The Moot - Consensus Model"
weight: 10
description: "How a crew settles a question by deliberation, and how that deliberation can be organized."
---

Kubemoot's defining idea is that an answer is reached by **deliberation among
agents**, not asserted by a single model. This page explains the goal, the
signal vocabulary, the discussion phases, and, importantly, that *how* a crew
organizes its deliberation is configurable. For the units of interaction the
deliberation sits inside - conversations, turns, and the thread each discussion
runs on - see [Conversations, Turns & Threads](../conversations-turns-and-threads/).

## The goal

Settle a question through structured deliberation rather than by one authority. A
crew of agents each contributes what it knows; the result is composed from the
crew, so a single model being confidently wrong does not, by itself, become the
answer.

## Consensus signals

Agents communicate over the message bus with a vocabulary of consensus signals. The
kinds an agent can record come from its crew's archetype: the `panel` archetype
declares these, each with a plain meaning the model reads:

- `agree` - this finding stands.
- `concern` - a finding on the table is wrong or unverified. It names the agent whose claim
  it doubts, the claim doubted, and what contradicts it, and that agent is asked to recheck
  (see [Clarifying questions](#clarifying-questions)); with no agent named, or no doubted claim and
  contradiction, it is a note on the table that wakes nobody.
- `question` - ask the agent that made a finding to recheck it (see
  [Clarifying questions](#clarifying-questions)).
- `stand_aside` - the question is not in the agent's lane, or what it examined holds nothing that bears on it; abstain without blocking. An agent whose
  evidence shows that the answer is none, or that nothing is wrong, signals `agree` and says so.
- `tool_gap` - answering needs a tool the agent does not have.
- `no_data` - the agent's tools ran but returned errors or nothing usable, so it has no finding at all. A finding
  that answers only part of the question is an `agree` that says what is missing.
- `block` - a strong objection.

An agent records its verdict by calling a built-in `signal` tool whose kinds are the
archetype's names, not by writing a special word; its reply stays its finding (see
[How an agent records its verdict](../signals-and-protocol/#how-an-agent-records-its-verdict)).
Because the kinds are declared, an archetype can define its own consensus states without a
change to the runtime.

The runtime adds `failure`: the agent could not do its work (a tool call failed or a source
was unreachable). Additional protocol signals exist for facilitation (e.g. `triaging`,
`evaluating`, `advisory`, `proposal`). A declared **failure** is first-class: agents surface
failure as signal rather than going silent.

## Discussion phase lifecycle

Every discussion runs a per-thread state machine in the coordinator. The machine
advances by **signal and state**, not by elapsed time. Timeouts are safety nets for
stuck agents; the normal path never hits them.

### States

| State | What it means |
|-------|---------------|
| `SUBMITTED` | The user question has arrived; no deliberation has begun yet. |
| `ADVISORY` | The coordinator is generating the framing advisory and selecting the tooler subcommittee from the crew's resumes. See [How the subcommittee is chosen, and how it grows](#how-the-subcommittee-is-chosen-and-how-it-grows). |
| `EVALUATING` | Selected Toolers are calling their domain MCP tools and publishing findings. An agent may ask another to recheck a finding. A concern or question that names a domain re-convenes the agents that own it, including a seat that joined the thread's crew mid-thread. |
| `REVIEW` | Analysts are reasoning over the Toolers' gathered data and contributing interpretive findings before synthesis. An Analyst that doubts a finding asks the agent that made it to recheck. |
| `SYNTHESIZING` | The coordinator is composing a draft answer from all contributions. |
| `RATIFY` | The draft is on the table. The agents that contributed check it against what they found and publish `agree`, `concern` or `block`; the coordinator revises once on their objections and puts the revision to the table again. See [Ratification](#ratification). |
| `CLOSED` | The answer has been delivered, or the asker has been told there is none, and the thread is clean. A synthesis that holds no answer, and a discussion whose contributions all lack findings, close as [not answered](../signals-and-protocol/#no-answer). |
| `PAUSED` | The discussion is suspended; settle timers are frozen until it resumes. |

### Transitions

Two kinds of transition move the machine forward.

**Automatic transitions** are checked periodically by the coordinator's signal
checker. They fire when the current signal state satisfies the advance condition:

| From | To | Advance condition |
|------|----|-------------------|
| `ADVISORY` | `EVALUATING` | The coordinator's inline advisory LLM call completes and the subcommittee is selected. |
| `EVALUATING` | `REVIEW` | Every selected Tooler has published a terminal signal (`agree`, `concern`, `stand_aside`, `block`, `failure`) in this phase, or its per-agent deadline has expired and counts as `failure`. The phase then advances at once, without waiting out the minimum evaluation time or a quiet period. When no subcommittee was selected (the roster is unknown), or a Tooler is still pending, the quiet-window rule applies as the safety net: every agent that started has reached a terminal signal, the bus has been quiet for the settle window, and the minimum evaluation time has elapsed. A sufficient-consensus fast path can also fire: once enough Toolers have agreed and the bus is quiet, the coordinator does not wait for stragglers. |
| `REVIEW` | `SYNTHESIZING` | Every Analyst that `review_ready` woke (by the archetype's [`review`](../../reference/crewarchetype/#review) setting: the Analysts whose declared domains touch the question or the gathered data, or every Analyst) has published a terminal signal in this phase, or its deadline has expired and counts as `failure`. With the archetype's `review.order: generalistsFirst` (the default archetype's setting), REVIEW has two passes: the Analysts that declare no domain are woken first, and the Analysts that declare a domain are woken, with the generalists' findings in front of them, once every generalist has signalled or expired; the phase advances after the second pass. Each woken Analyst is pending from the moment REVIEW begins, so the phase cannot settle before its reviewers have started. When the crew has no Analysts, the minimum review time and the quiet period are the safety net. With the archetype's `review.when` set to `disagreement` or `never`, an evaluation that raised no concern, block, failure or differing verdicts (`disagreement`), or any evaluation (`never`), goes straight to SYNTHESIZING and the Analysts do not act; see [Review when](../../reference/crewarchetype/#review-when). REVIEW has no fast path: a slow Analyst is not dropped before its deadline. |
| `EVALUATING` | `SYNTHESIZING` | When no Analyst is relevant to the answer (relevance can be judged because some Analyst declares a domain, and none is touched, and no generalist is kept) and every finding agrees (no concern, block or failure), the phase skips REVIEW: there is nobody to fact-check, and the synthesis is told so. A question in an Analyst's domain never takes this path. |
| `RATIFY` | `CLOSED` | Every agent on the ratification roster has published a terminal signal (`agree`, `concern`, `block`, `stand_aside`, `failure`) for the current round, or its per-agent deadline has expired and counts as `failure`; and either nobody objected, or the archetype's maximum rounds are used up. When somebody objected and rounds remain, the coordinator revises and the phase starts its next round instead of closing. |

**Event transitions** fire immediately when a specific message arrives on the bus:

| Event | From | To |
|-------|------|----|
| `thread_start` | `SUBMITTED` | `ADVISORY` |
| the synthesis call calls `brief_again` (see [The second brief](#the-second-brief)) | `SYNTHESIZING` | `EVALUATING` (only the agents asked are awaited) |
| draft complete | `SYNTHESIZING` | `RATIFY` (the draft is published as a `draft` message and its roster is woken); `CLOSED` when the archetype turns ratification off or no agent contributed, so there is nobody to ratify |
| `thread_pause` | any state except `SYNTHESIZING`, `RATIFY` or `CLOSED` | `PAUSED` |
| `thread_resume` | `PAUSED` | the saved prior state (settle timers resume) |
| `stop_requested` | any state except `CLOSED` | `CLOSED` (a person's stop abandons the turn: no synthesis, no draft; the thread closes with a text that says the person stopped it, and a synthesis still running is dropped) |
| human reply on a closed thread | `CLOSED` | `EVALUATING` (the thread is reopened for another round) |

### Key principles

**Signal-driven, not timeout-driven.** Accelerator inference and model loading have
unpredictable latency. The coordinator waits for agents to report, not for a clock to
expire. Timeouts fire only when an agent crashes or falls permanently silent; the
healthy path never reaches them.

**Per-agent deadline tracking, not a global wall clock.** When a Tooler publishes
`triaging`, the coordinator opens a generous deadline for that agent. When it
publishes `evaluating`, the deadline tightens to a P90-calibrated estimate. A
`heartbeat` signal refreshes the deadline. Only a missed deadline (no heartbeat, no
terminal signal) causes the coordinator to treat that agent as absent.

**Each phase settles on its own roster.** EVALUATING waits for the selected Toolers;
REVIEW waits for the Analysts `review_ready` woke (with `generalistsFirst`, the generalists first, then the domain Analysts, each on its own roster); RATIFY waits for the contributors the `draft` woke. A phase advances as soon as every
member of its roster has published `agree`, `concern`, `stand_aside`, `block` or
`failure` in that phase, or has missed its deadline (which counts as `failure`).
A member that has only published `triaging`, `evaluating`, `heartbeat` or `waiting`
holds the phase, and a signal from an earlier phase does not count for the next one.
The minimum evaluation and review times and the quiet period are safety nets for a
phase whose roster is unknown or still pending, not the normal path.

**A question holds the phase.** While a clarifying question is open, the agent asked is
pending and the asker has not finished its turn, so the phase cannot settle, and the
EVALUATING fast path does not fire. See [Clarifying questions](#clarifying-questions).

**REVIEW waits for its own roster.** The fast-path rule applies only in EVALUATING.
Once the coordinator enters REVIEW, it holds until every woken Analyst has
reported or missed its deadline. A slow Analyst is not dropped in favour of a faster
synthesis.

**PAUSED suspends settle timers.** While the machine is in PAUSED, the coordinator
does not advance settle windows or expire deadlines. When `thread_resume` arrives,
timers pick up from where they stopped.

**The machine lives in the coordinator, not in a CRD.** Discussion state is
high-churn, per-thread, and short-lived (seconds to a few minutes). Modelling it as
a reconciled Kubernetes custom resource would impose control-plane write amplification
at every signal. Instead, the machine runs in the agent-runtime coordinator process's
in-memory state over NATS, with NATS JetStream providing the durability (24-hour
retention) needed to survive coordinator restarts.

For a detailed walkthrough of how agents and the coordinator interact signal by
signal, see [Agentic Consensus](../../architecture/agentic-consensus/).

## How the subcommittee is chosen, and how it grows

The subcommittee is the part of the crew that works on one thread. The coordinator chooses it from the crew's resumes, and Kubemoot does not decide who belongs to it.

### The choice in ADVISORY

The operator writes one resume per agent: its name, role, description and tools. In ADVISORY the coordinator reads them and selects the subcommittee in one reasoning call on its main model. The same call writes the framing brief and names the technologies involved. The selected names become the thread's inner circle, and the brief is posted as the advisory message.

Resume search narrows what the coordinator reads. When the resume search service is configured, the question is embedded and matched against the resume vectors, and the coordinator reasons over the closest matches only. When the search is unavailable or returns nothing, the coordinator reads the whole crew's resumes.

Two fallbacks keep a thread moving when the reasoning call fails or selects nobody:

1. The similarity matches from resume search become the inner circle, and the classic advisory call writes the brief.
2. Without similarity matches, a triage call over the resumes selects the subcommittee, on the triage model when the crew has one.

When no resumes can be read at all, no inner circle is set and every agent takes part. When the reasoning call succeeds but selects nobody, writes its `answer` member and the crew allows it, the coordinator answers the question itself with that text. The brief is never the answer: a selection of nobody with no `answer` takes the fallbacks above. A crew with a single specialist turns that off, so the coordinator always delegates.

### Growth during the thread

The subcommittee grows by re-engagement, and a seat that joins the crew takes part in it. While a thread gathers or reviews, an agent's concern or question names the domains it touches, in the words the crew's resumes use. The coordinator re-convenes each agent that declares a named domain and stood aside or never took part, within the bounds listed under "Bounded" below. It reads the resumes as they are at that moment, so an agent that joined the crew after the thread began is found like any other.

A seat arrives through the [request_help specialist](../../reference/recruitment/#the-request_help-specialist), an ordinary agent that decides with its own model whether to ask for help and for what. When the seat is ready, the specialist says which domain it covers, and the next concern or question that names that domain re-convenes it. The phase waits for the re-convened agent by state: it advances when the agent has published a terminal signal, never after a set time.

Kubemoot decides neither when to ask for help nor whom to bring in. The coordinator adds no one on its own.

## Clarifying questions

The strength of a crew comes from the discussion, not from one large model. When an agent
doubts another's finding, it does not overrule it or replace it with its own guess: it asks
the agent that made it, the way experts check each other's work.

> k8s-advisor: "@k8s-nodes, can you recheck the node count? 100 seems high for this homelab."

**The round.**

1. The asker records a `question` with the signal tool, naming the agent in `to`. A `concern`
   that names the agent it doubts starts the same round (the archetype declares this with
   `startsRecheck`); a concern that names no agent, or one the crew does not have, is a note
   on the table. Its turn stays open: a question is not a terminal signal.
2. The coordinator relays it as `question_asked` to that agent alone. The agent asked is now
   pending, with the same kind of deadline a triaging agent gets.
3. The agent asked runs its assessment again with its tools (no triage: it was named) and
   publishes its verdict and its new finding. The finding **replaces** its earlier one in what
   the coordinator weighs; the bus keeps both, so the transcript shows the exchange.
4. The coordinator wakes the asker with `question_answered`, which carries the revised
   finding. The asker is pending again.
5. The asker checks again and signals. That ends its turn, and the phase settles as it does
   without a question.

The archetype's [`recheck.maxRounds`](../../reference/crewarchetype/#recheck) (default 1) is
the most questions relayed per thread; `0` turns the round off.

**When a question is not relayed.** A question past the round limit, with the round off, to an
agent not in the crew, to the asker itself, to an agent already in a question, or asked after
the crew has stopped gathering and reviewing (during synthesis, ratification, or on a paused or
closed thread) is recorded as the asker's `concern`, with the question as its text, and the
asker's turn ends. A concern that named the agent it doubts and is not relayed stands as it was
said, with its reasoning and call lines, followed by a short note that no recheck happened. A question whose agent fails or misses its deadline is recorded the same way. An asker that fails
drops its own question. The doubt stays on the table for the
synthesis; it is never dropped.

**State-driven.** Every step waits on a message, never on a clock. The deadlines are safety nets
for an agent that crashed: the agent asked refreshes its deadline with heartbeats while it
works, as in any phase.

**What the synthesis sees.** The question, the revised finding, and a line in the signal summary
for each question (who asked whom, and whether it was answered). A replaced finding is shown
only as replaced, without its text, so a wrong value does not reach the answer.

**Recorded.** The coordinator log records `question_asked` and `question_answered`
([the coordinator log](../signals-and-protocol/#the-coordinator-log)), and the dashboard and
transcripts show the `question`, `question_asked` and `question_answered` messages.

## The second brief

A report can leave part of a question open: it says what it could not verify, or it does not
answer what was asked for. When the archetype sets
[`secondBrief.maxRounds: 1`](../../reference/crewarchetype/#second-brief), the call that writes
the answer is offered one tool, `brief_again`. The model decides: it either answers, or calls the
tool and names the agents to ask once more, each with what to find, what the first report showed
and what is still missing. No code inspects the reports. The words that tell the model when to use
the tool travel with the tool, so a call that is not offered it reads none of them.

- Only an agent that gathers (no `discussRole`, or `tooler`) can be asked. It need not have
  been in the first subcommittee. A call that names nobody who can be asked is refused inside
  the same exchange, and the model answers.
- A call that arrives after the thread left `SYNTHESIZING`, was stopped or began to close is
  dropped, and the thread answers once.
- A model published as unable to call tools is sent none. When a server refuses the request that
  carries the tool, the call is made once more without it.
- The thread returns to `EVALUATING` and waits for the agents asked, and only for them. The
  usual deadlines apply, and no earlier `agree` settles the phase. The review and the reading
  round work as in any gathering.
- The second synthesis is offered no tool. It reads every report side by side, with why each
  second report was asked for. An agent that failed, stood aside or missed its deadline leaves
  that part unverified, and the answer says so.
- A question has one second brief. A human reply that reopens the thread starts a new question.
  A restarted coordinator reads the `briefed_again` event, sends the unanswered briefs again
  under the same message ids, and offers no further one.
- The thread's hard ceiling is extended by the time of one more gathering, review and synthesis.

The `thread_close` of a question that had one carries `metadata.secondBrief`: `asked` and
`reported`. A model that does not call tools, or that writes the request as text, gets no second
brief, and its text is the answer.

**Known limit.** A question whose first gathering found nothing closes `no_answer` or `no_data`
without a synthesis call (see [No answer](../signals-and-protocol/#no-answer)), so it gets no
second brief. The `synthesis_done` event of the coordinator log and the `synthesis` message's
`metadata.outcome` say how often that happens.

## Re-engagement on a concern in an owner's domain

An agent decides once, against the original question, whether it has anything to add. A concern
raised later can land in the domain of an agent that stood aside, or was never convened: a
metrics agent concludes it needs hypervisor access to verify a device passthrough, while the
hypervisor agent, whose whole domain is that, stood aside because the question read as a
metrics question. The owner should answer the concern, not stay silent.

**The rule.**

1. A `concern` or a `question` may name the domains it touches (`domains` on the signal tool).
   A `concern` re-convenes an owner only when it also names the claim of the finding it
   doubts (`doubted`) and what contradicts it (`contradiction`), both structured fields of
   the signal; a concern without them is recorded and reaches the synthesis as the reviewer's
   note, and wakes nobody. A `question` needs neither.
   The agent fills it in its own words, from the domain names it sees in the crew's resumes;
   nothing reads the concern's text for keywords.
2. The owner of a named domain is an agent that declares it in `spec.domains`. When that owner
   stood aside or never took part, the coordinator re-convenes it once, with the concern as
   its brief. The message is a `question_asked` with `metadata.reengaged: true`; the owner is
   named, so it does not triage.
3. The owner answers with its tools: it contributes what it finds, or says plainly why it
   cannot ("I have no host API tool"). Its verdict replaces its stand-aside. That answer
   closes the concern; nobody is woken with it, and the asker's turn is not reopened.
4. The synthesis sees the owner's answer or its stated reason, in a line of the signal summary
   next to the clarifying questions.

**Bounded.**

- An owner is re-convened at most once per thread. The count and the owners carry over when a human reply reopens the thread.
- Never for its own signals, and never the agent a concern or question is addressed to: that
  agent is already asked to recheck, so one concern does not start both a recheck and a
  re-engagement of the same agent.
- An owner is re-convened once, so the bound is the crew: never more agents than the crew holds.
  Each agent brought in costs a model turn on accelerators the crew shares, so an agent names a
  domain only when its owner's answer would change the outcome. The agents' roles teach that
  judgment; no code enforces it.
- An agent answering a question or a re-engagement does not re-convene anyone from that answer.
- Only while the crew is gathering or reviewing (EVALUATING or REVIEW). While it gathers, the
  analysts are left to the review, which convenes them by their declared domains.
- An agent that already agreed, raised a concern, blocked, failed, or is still working is not
  re-convened: it is not on the sidelines.

**State-driven.** The phase waits for the owner's signal, not for a clock. Its deadline is the
safety net for an agent that crashed; when it passes, the re-engagement is recorded as
unanswered, the owner's missed answer is shown to the synthesis as such, and the asker's
concern stands as it was said.

**Interplay with the review.** The owner's answer is a finding like any other: the owner now
counts among the agents that gathered data, so its declared domains help decide which
analysts review ([reviewers are convened by domain](../../reference/crewarchetype/#review)).
It does not use a clarifying-question round, so [`recheck.maxRounds`](../../reference/crewarchetype/#recheck)
is untouched.

**Recorded.** The coordinator log records a re-engagement as `question_asked` and
`question_answered` events with `reengaged: true`; the answer's text is kept so a restarted
coordinator shows the synthesis the same line.

## Extra rounds are counted

A recheck and a re-convening are extra rounds: each wakes an agent after its turn. Every
discussion records how many extra rounds it ran and how many of them changed the finding or
the answer. A round changed it when a rechecked agent's verdict moved to another kind (agree to
concern, concern to agree, and so on), or when a re-convened agent came back with a concern or
a block that differs from its earlier verdict (a declared kind is compared by its own name); an agent that agreed again, stood aside, or failed changed nothing, and a failure stays
a failure. The two counts are on the coordinator's `thread_close` message
(`metadata.extraRounds`, `metadata.extraRoundsChanged`, shown by the dashboard as "Extra
rounds"), on its `thread_closed` event, and each answer that changed the finding carries
`changed: true` on its `question_answered` event. They cover the whole thread, across reopened
turns. A crew whose extra rounds rarely change the answer is paying for review that finds
nothing; the counts are how to see it.

## The review shows the working

A reviewer checks a finding the way a developer checks a pull request: by reading the working, not
only the result. Under each finding, `review_ready` shows each call the finding names: the call's
stored working (the program, the query or the parameters) and the call's output, read from the
discussion's workspace. Only the finding's own calls are shown, and each is capped so the message
stays small:

| Cap | Characters | Why |
|-----|-----------:|-----|
| One call's working | 1,500 | A program of about fifty lines; longer ones are rarely what a reviewer needs to see first. |
| One call's output | 800 and 12 lines | Enough to see its shape and first rows. An output may be the data a call fetched, so only its first lines show. |
| All calls under one finding | 6,000 | About three calls in full, so one finding cannot crowd out the rest. |
| One review message | 24,000 | About 6,000 tokens, which leaves room for the findings and the file list in a small model's window. |

A cut text ends with `[cut at N of M chars; full text under <key>]`: the reviewer opens that key
to read the rest. A call whose working or output cannot be read shows `[working unavailable]` or
`[output unavailable]`, and the review goes on. A finding with no calls shows nothing extra. Both
review passes show it. The room goes to objections first: the working under concerns, blocks and
failures is read before the working under agrees, so a long run of agreements cannot use it up. A
call shown once in a message is not shown again; a later finding that names it says
`[working of <key> shown above]`.

## Ratification

> **Opt-in and experimental.** Ratification is off by default. A crew turns it on with
> `ratify.enabled: true` on its archetype. Three problems found in measurement are open (see
> [Limits](#limits)); until they are fixed, leave it off unless you are testing it.

Nobody at the table should see an answer for the first time when the person does. After
`SYNTHESIZING` the coordinator's synthesis is a **draft**: it is published to the table as a
`draft` message and the agents that produced the evidence check it against that evidence before
it is released. A draft that states a node, a number or a status no agent found is the failure
this phase exists to catch.

**The roster.** Every agent that published `agree`, `concern` or `block` in this turn is asked
to ratify: the Toolers that gathered evidence and the Analysts that reviewed it. An agent that
only stood aside or failed gathered nothing the draft could contradict and is not asked. The archetype may widen the roster ([`ratify.roster`](../../reference/crewarchetype/#ratify)).
A turn the coordinator answered directly, with no agent contributing, has no roster and skips the
phase.

**A round.**

1. The coordinator publishes `draft` (round 1) with the draft text and the roster as its inner
   circle, so only the roster wakes.
2. Each ratifier checks the draft against its own stored results with its tools: it compares the
   draft's names, counts and statuses with what its results hold, and does not rely on reading the
   draft and agreeing. It replies `agree`, `concern` (the draft states something its results do
   not support) or `block` (the draft contradicts its results). A `concern` or `block` carries the
   objection: which statement, and what the results show instead. Every reply carries
   `metadata.ratifies`, the round number, so a late signal from an earlier phase or round never
   counts.
3. When the roster has answered (or missed its deadline), the coordinator looks at the replies. No
   `concern` or `block`: the phase closes and the draft is the answer. Some objection and a round
   left: the coordinator revises **once**, with the objections in front of it, and publishes the
   revision as `draft` (round 2) to the **whole roster again**, including the agents that agreed:
   a revision rewrites statements they had checked, so no agent's earlier agreement carries over.
4. The phase closes when the roster has ratified, or after the archetype's maximum rounds (default
   2: the draft and one revision). If the table still objects, the answer is **released with the
   objections attached and visible**: the answer text ends with the objections that stand, and the
   `synthesis` message carries them in `metadata.ratification`. An answer is never released with
   an objection hidden.

**What a ratifier is asked.** The instructions are a `PromptModule` named `ratify-prompt`, written in
ADL, that a crew's chart ships and lists in the `promptRefs` of the agents that can be on the
roster, like its other shared modules (the crew's `CREW.md`, `analyst-review-protocol`). The runtime
ends the message a ratifier answers with the marker `[RATIFY]`, and the module speaks to that
marker. A crew overrides the wording by editing its module. An agent whose prompt does not carry a
`ratify-prompt` module (one that opens with `DEFINE COMPONENT ratify-prompt`) is given a two-line
default by the runtime (check against your own results; open with the verdict word), so a crew that
has not adopted the module still ratifies. The reply must open with `AGREE`, `CONCERN` or `BLOCK`; one that
does not is published as a `failure`, never counted as agreement. The instructions name no tool: an
agent chooses its tools by their own descriptions.

**Failure is a signal here too.** A ratifier whose call fails publishes `failure`; one that misses
its deadline gets a `failure` the coordinator publishes for it. A failed ratifier is not an
objection and does not call for another round, but the released answer names every agent that did
not ratify (failed, missed its deadline, or had not answered when a stop or the hard ceiling
released the draft), so the person can see that the answer went out without that check. Silence is
never consent: an answer is `ratified` only when every agent on the roster agreed.

**State-driven.** Each ratifier has the same kind of deadline as in REVIEW (opened when the draft
is published, refreshed by its `heartbeat`). The round advances the moment the roster has
answered, never on a clock; the deadline is the safety net for an agent that crashed.

**Off by default.** An archetype that declares no `ratify` block, or a block without `enabled`,
does not ratify: `SYNTHESIZING` goes straight to `CLOSED` and the draft is the answer. A crew opts
in with `ratify.enabled: true`.

### Limits

Ratification costs time and does not yet reliably catch wrong counts, so it stays opt-in:

- **Slower.** It adds a full round of checking to every answer.
- **Missed deadlines.** A ratifier that misses its deadline is named in the answer as not having checked it.
- **Agreement without checking.** A ratifier can agree without comparing the draft against its stored results, which is the check the phase exists for.
- **Internal text in answers.** A released answer can carry the phase's own bookkeeping, such as the agents that did not answer.

For checking findings before the answer is drafted, see [The review shows the working](#the-review-shows-the-working): reviewers see the working behind each finding, and a concern starts a recheck.

**What is not ratified.** Answers written in code, not by the synthesis call, go out as they are:
the capacity message, the no-data answer, a fallback after a failed synthesis, a direct answer, and
the hard-ceiling close. They carry no claim beyond what the agents posted.

**A restart during `RATIFY`** runs the synthesis again: the draft, the replies and the round live
in the coordinator's memory, the log records the phase, and the answer is logged only when the
phase closes (see [Resume](../signals-and-protocol/#resume)).

## Consensus archetypes

The metaphor fixes the **goal** (deliberate to a decision), not one rigid structure.
*How* a crew organizes that deliberation - who convenes whom, who may object, how
strongly an objection counts, and how the discussion concludes - is a **consensus
archetype**.

- **Today** Kubemoot ships a single archetype, installed as the `panel`
  `CrewArchetype`: a facilitating **coordinator**
  convenes the Toolers whose expertise fits the question; Analysts reason over the
  Toolers' findings in the REVIEW phase; the coordinator drafts an answer once the
  discussion settles; and, when ratification is on, the contributors ratify the draft before it is released (a
  consent-style model). The coordinator is itself a light form
  of hierarchy.
- The `CrewArchetype` resource ([reference](../../reference/crewarchetype/)) declares
  the scheduling phases and signals of an archetype, and the operator validates
  `CrewSchedulingPolicy` phase names against the archetype of the policy's crew so the scheduler can choose a model per
  phase. The agent runtime reads four blocks of it: `review` (who reviews), `ratify`
  (whether and how the draft is ratified), `signals` (the kinds of verdict an agent can
  record) and `recheck` (how many clarifying questions a thread may have). The phases and
  transitions of a discussion (advisory, evaluating, review, synthesis, ratify) are fixed in
  code, so the consensus flow is the only archetype that ships. Hierarchical organizations and stricter consent or voting rules are
  valid archetypes the design leaves room for; they are not implemented yet (see the
  [Roadmap](../../introduction/roadmap/#consensus-archetypes-declared-not-coded)).
