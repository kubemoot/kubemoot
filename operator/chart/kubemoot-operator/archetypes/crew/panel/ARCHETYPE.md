---
description: "A coordinator picks which specialists take the turn, each answers from its tools and signals agree, concern, question or block, a doubted finding is rechecked once, and the coordinator writes the one answer."
roles:
  - name: coordinator
    description: "Opens the turn by choosing who takes it, settles it and writes the answer the person reads."
  - name: tooler
    description: "Gathers facts with its tools and reports what they returned."
  - name: analyst
    description: "Reviews the findings and checks them against what the tools returned."
  - name: researcher
    description: "Offers advisory input from its sources; it does not settle a turn."
phases:
  - name: triaging
    role: gatekeeping
    description: "Coordinator probes which agents should join the thread."
  - name: mulling
    role: deliberation
    description: "Agents reason about the question with their full mulling model."
  - name: triage
    role: deliberation
    description: "Agents triage with a lighter model: a quick 'should I contribute?' assessment."
  - name: evaluating
    role: deliberation
    description: "Active deliberation phase: agents emit agree / concern / stand_aside / block signals."
  - name: synthesis
    role: closure
    description: "Coordinator synthesizes the deliberation into a response."
# The kinds of verdict an agent records with the signal tool. The runtime offers each agent one
# tool, signal, whose kinds are these names and whose description carries these meanings. The
# runtime knows what each of these names does in a phase; an archetype may declare other kinds,
# which are recorded and shown to the synthesis.
signals:
  - name: agree
    meaning: "Your answer stands: it answers your part of the question, or some of it, from what you examined. When what you examined shows that the answer is none, or that nothing is wrong, that is your answer: say so. Say what is missing when it answers only some."
  - name: concern
    meaning: "A finding on the table, yours or another agent's, is wrong or unverified. Say which claim, why, and what shows it. Name in to the agent whose claim you doubt: it is asked to recheck, answers, and you then signal again."
    addressed: true
    startsRecheck: true
  - name: question
    meaning: "You doubt a finding and want the agent that made it to recheck. Name that agent in to and ask what to check; it re-runs its assessment and answers, then you signal again."
    terminal: false
    addressed: true
  - name: stand_aside
    meaning: "The question is not in your lane, or what you examined holds nothing that bears on it."
  - name: tool_gap
    meaning: "Answering needs a tool you do not have. Say which tool."
  - name: no_data
    meaning: "Your tools ran but returned errors or nothing usable, so you have no finding at all. Say what was missing."
  - name: block
    meaning: "A finding or the emerging answer contradicts what your tools returned and must not stand."
# One clarifying question per thread, started by a question or by a concern that names the agent
# it doubts. 0 turns the round off: either is then recorded as a concern.
recheck:
  maxRounds: 1
# One second brief per question: the call that writes the answer may instead ask a gathering agent
# once more for what stayed unverified. 0 turns it off.
secondBrief:
  maxRounds: 1
# Only the analysts whose declared domains touch the question or the gathered data review. With
# no match, the best-matching analyst reviews alone. Set convene: all to have every analyst
# review. The analysts that declare no domain (a calculator that computes over stored results)
# review first; the analysts that declare a domain review after every one of them has replied,
# with their findings and the working behind them in front of them. Set order: together to review
# at once. The chart value archetypes.panel.review.when sets when the review runs.
review:
  convene: domain
  fallback: primary
  order: generalistsFirst
ratify:
  enabled: false
# The scheduling default of every crew on this archetype that names no CrewSchedulingPolicy in
# spec.schedulingPolicyRef. The panel's calls are tool-using: mulling needs a model that calls
# tools, triage is a short classification call ranked by measured speed, and size follows a
# middle quality bias. A crew that needs more names its own policy.
scheduling:
  qualityBias:
    default: "0.5"
  rules:
    - phase: mulling
      require:
        matchLabels:
          capability/tool-calling: "true"
    - phase: triage
      preferFaster: 50
stateMachine:
  initial: triaging
  transitions:
    - from: triaging
      to: evaluating
      "on": all-triaged
    - from: evaluating
      to: synthesis
      "on": settled
---
DEFINE DOMAIN panel
DESCRIPTION How a crew's agents deliberate as a panel: a coordinator opens the turn, the specialists whose lane it is answer, and the coordinator settles it and writes the answer
ASSERT the coordinator chooses who takes a turn; a specialist whose lane the request is not in stands aside
ASSERT every agent records its verdict with the signal tool, and a turn is settled by those signals
ASSERT a finding another agent doubts is rechecked by the agent that made it, once, before the turn settles
ASSERT the coordinator writes the one answer the person reads; what the specialists found is its material
