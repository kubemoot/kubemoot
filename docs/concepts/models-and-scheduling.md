---
title: "Models & Scheduling"
weight: 40
description: "Loose model coupling and just-in-time accelerator scheduling."
---

A crew never names a model. It declares the capabilities its agents need, and Kubemoot
does the matching. A crew that names a model is tied to one cluster's hardware; a crew that
names capabilities runs anywhere.

## Three layers

| Layer | Who owns it | What it declares |
|---|---|---|
| The crew | The crew author | Capabilities and labels of need: `tool-calling`, `reasoning`, a preferred size. Never a model name and never a server. |
| The catalog | The cluster owner | Which models exist, on which servers and accelerators, and the labels each carries: its size, its context window, and its abilities. |
| Kubemoot | The scheduler | Matches the two on every call, by what is available right now and what fits. |

The crew says what it needs, the catalog says what the cluster has, and the scheduler joins
them. Changing a model happens in the catalog. No crew is edited or redeployed. See
[Ask for capabilities, never a model](../../user-guides/build-a-crew/#ask-for-capabilities-never-a-model)
for how a crew declares its needs, and
[Adding a model to the catalog](../../reference/models/#adding-a-model-to-the-catalog) for how
a cluster owner supplies one.

### What a label can say today

The catalog's labels describe a model's size, its context window, and its abilities. They do
not describe measured quality for a kind of work, such as a model that reviews well compared
with one that gathers well. A crew never asks for that either: it asks for the abilities and
the size it needs, and Kubemoot [learns how well each model build does each kind of work](#measured-quality-per-kind-of-work)
and weighs that against the size at each call.

Kubemoot composes capability from **many small models** rather than one large one,
and it binds an agent to a model **as late as possible**. Two ideas make that work:
loose model coupling and just-in-time scheduling.

## Crews do not know the accelerator topology

A crew is agnostic of the accelerator topology. It declares what its agents need (abilities,
and a kind of work such as `gather`, `calculate`, `fact-check`, `answer` or `triage`) and never
which accelerators exist, how many there are, where they run, whether they are owned or
leased, or whether the model on an accelerator was fixed by the cluster owner or chosen by
Kubemoot. The same crew runs unchanged on one machine with one accelerator and on a large
cluster.

The reason is portability. Accelerators come and go: leased capacity stops, a node goes down,
an accelerator is lent to another workload. An owner may run every model by hand or let
Kubemoot schedule them, and the crew must not care which. A crew that knew the topology would
need an edit each time the topology changed.

- **The crew author** owns the needs: capabilities and a kind of work.
- **The cluster owner** owns the catalog and the accelerators behind it: which models, on
  which servers.
- **Kubemoot** owns the matching, on every call, against what is available at that moment.

### Taking charge as an owner

An owner who wants one fixed model on an accelerator sets `swappable: false` on that
accelerator's `ModelServer`. Kubemoot then keeps that model resident the whole time: it never
puts it to sleep, wakes it, loads it or unloads it, and it offers only that model for
placement. Every call that lands on that server runs that model, and no crew is edited and no
crew ever sees the field.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: my-gpu
spec:
  type: vllm
  swappable: false
  pinnedModel: qwen3:14b      # the served name; needed only when the server offers several
  serviceRef:
    name: vllm
```

- **One model on the server:** `pinnedModel` is optional, and the server's only model is the
  fixed one.
- **Several models on the server:** `pinnedModel` is required and names the one to serve. The
  other models stay on the server but are not offered by it. A `pinnedModel` the server does not
  serve is rejected, and a server that offers several models with no pin reports
  `status.phase: InvalidPinnedModel` and takes no work until it is named.
- **Per accelerator or all of them:** set it on one `ModelServer`, or on every one to make all
  of the model choices yourself. A server left swappable is scheduled by Kubemoot as before.

Only the model choice on that accelerator is fixed. Crew work on it is still scheduled:
queueing, how many calls run at once, and which call goes next. The quality of the fixed model
is still recorded, so you can compare it later with what Kubemoot would have chosen.

Kubemoot keeps the fixed model resident. A vLLM model found asleep (when the server starts, or
when `swappable` turns `false`) is woken once and never put to sleep again. An Ollama model is
loaded with `keep_alive: -1`, so it stays loaded whatever the server's own `OLLAMA_KEEP_ALIVE`
is, and sets that again after every call, because Ollama's chat API resets the expiry on each call. While the model is being made resident, or if that fails, the server is not ready and
`status.message` says why; no work is placed on it until the model is resident.

You can change `swappable` and `pinnedModel` at any time. Turning `swappable` to `false` is a
transition, not a switch: the other models that are awake are put to sleep once, so the
accelerator has room, the fixed model is woken if it is asleep, and after that Kubemoot changes
no model on the server. Turning
it back on (or removing the field) offers the server's other models again, and Kubemoot resumes
sleeping and waking them as calls need them.

#### How people grow into scheduling

Most first-time users define their own models on their own single GPU. Naming the model that
GPU serves, with `swappable: false`, is the simplest way to start: the model stays loaded and
nothing switches. As you add accelerators you may find Kubemoot schedules them better than you
do by hand, because it can place each call on the accelerator that already holds the right
model and switch models only when that pays. You can turn swapping on for one accelerator at a
time, whenever you choose, by removing `swappable: false` from that `ModelServer`.

See [Adding a model to the catalog](../../reference/models/#adding-a-model-to-the-catalog) and
the [`swappable` and `pinnedModel` fields](../../reference/models/#a-server-that-serves-a-fixed-model).

### When no model has a required ability

When the accelerators available cannot match a capability or a size an agent requires, Kubemoot does
the best it can with what it has, and says so. It does not fail the agent.

- **The call goes to the best available model.** Every available model becomes a candidate,
  ranked by how many of the requirements it meets, then by the measured quality of the
  kind of work the agent does, then by size. A required size counts as one requirement: a model of at least that size class, so a smaller model is the lesser model the notice names. While any model meets every requirement, only the
  models that do are candidates, as before.
- **The status says so as information.** The `Agent` stays `Running` and gains the condition
  `ModelDegraded=True` (reason `UnmetCapability`) naming the missing capabilities (a size as "a model of at least large") and the model
  used. Its `Crew` keeps `CapacityAvailable=True`. The condition clears when a placement meets
  every requirement again.
- **The discussion table says so.** When an agent's turn runs on a model missing a capability it
  asked for, Kubemoot puts one plain notice on the table, from Kubemoot rather than from an
  agent: "The capability the agent asked for (tool-calling, or a model of at least large) could not be matched by the
  accelerators available in the cluster. Its work ran on a lesser model (the model), so quality
  may be lower and it may take longer." The reviewers and the coordinator read it like any
  message on the table. It is posted once per agent per discussion, and again only if the model
  the agent used changes.
- **A missing tool-calling means no tools.** A model that cannot call tools cannot gather. The
  call is sent without tool definitions, the agent is told that no tool-capable model was
  available, and it answers from general knowledge and says so. The notice adds that its
  findings are unverified.
- **The evidence is kept apart.** Quality evidence is recorded as usual, since it measures that
  model on that work. A fitness run records each degraded placement (the agent, the missing
  capabilities and the model used), so a run with degradation never compares as equal to one
  without.

`Unschedulable` now means no available model can run the agent at all: none is available, or
none can hold the agent's context window (a required `kubemoot.ai/context-tokens`), since a
prompt that does not fit fails outright. A runtime that
predates the notice still calls the degraded candidate, and only the notice is missing.
See [Crew status and conditions](../../reference/crew/#status-and-conditions).

## Loose model coupling

An `Agent` spec names no model. It declares abstract **capabilities** -
`tool-calling`, `reasoning`, `kubernetes`, and so on. Concrete models are separate
resources: a `Model` (an LLM, by capability labels, not a hardcoded name) served by a
`ModelServer` (an inference server on an accelerator, such as vLLM, the currently preferred engine, or Ollama).

The match between the two is made by a `CrewSchedulingPolicy`, whose rules select
candidate `Model` CRs by their labels. Because the agent never names
`qwen3:8b` (or any model), you can swap models, add a server, or re-tier a crew by
changing labels and policy - not by editing and redeploying every agent. The same crew
runs unchanged on different hardware.

## A kind of work is declared, never a model

An agent can declare its kind of work in one word, `spec.work`: `gather`, `calculate`,
`fact-check`, `answer` or `triage` (see the [Agent reference](../../reference/agent/#specwork)).
The word describes what the agent does, so it is shared by every crew and says nothing
about any model. With no word, Kubemoot derives one from the agent's discuss role and
phase: a worker in evaluation gathers, an analyst in the checking step fact-checks, the coordinator in
synthesis answers, and a triage call triages.

The word is recorded on every model call, and the discussion receipt shows it on each
agent's line next to the model it used. The scheduler also reads it: at each call it scores
the available models by what was [measured about them for that kind of work](#measured-quality-per-kind-of-work),
since one model may gather well and fact-check poorly.

One limit applies until finer words exist: all of a coordinator's non-triage calls (mulling, advisory and synthesis) are recorded as `answer`, and a declared word applies to all of an agent's non-triage calls, so data kept per kind of work mixes those calls.

## No model name is built in

No model name is built into the agent runtime. The operator binds a model to an agent when one is
feasible, and that binding is a preference: each call takes its model from placement, over the models
the ready servers offer now. When the bound model is on no ready server, or the operator bound none
yet (an agent created while no model was feasible), the call goes to the best available model, the
largest one a ready server has, and the runtime logs that it did. It is the same best-effort rule as
[a model lacking an ability](#when-no-model-has-a-required-ability): the call runs, and Kubemoot says
which model it used. A coordinator on a crew of its own answers with the model the cluster has, never
with a name it was shipped with.

The same holds for the operator's candidate list. The list names every model of the crew's catalog,
ready or not, so a ranking read from it is limited to the models a ready server has now: a model that
only a server which is down or still starting holds is never chosen, and the call goes to the best model
a ready server has. A model on a server that is not ready is not a fallback to wait for. This applies when the servers' readiness is known. When no server state can be read (an install with no placement service, or a read that failed), readiness is unknown, not "no ready server": nothing is filtered or refused on it, and the call runs on the server the agent is bound to, with the model it is bound to. The degradation is never silent: the runtime logs which models it dropped and which it chose, and the call's model reason in the turn's stats and trace says the same.

When no ready server offers any model, no call can run. The crew's answer then names the cause, "No
agent could answer: no model server can serve this crew right now.", and never suggests the question
needs rephrasing. The crew's `Ready` condition stays `True` in that state, as it does for any crew
that is reconciled as declared: whether a model can run the agents is the separate `CapacityAvailable`
condition and the `WaitingForCapacity` phase (see [Crew status and
conditions](../../reference/crew/#status-and-conditions)). A crew whose coordinator has a model in the
catalog reads `CapacityAvailable=True`, and the runtime places each call on what the servers have.

## The model catalog

The cluster owns its models, not the crews. Every model server reports the models it has, and
the cluster owner can add Model objects next to the servers to download a model, to say what
a server cannot (a vLLM model's parameter count and abilities, which the `kubemoot-vllm` chart
declares for its own models), to add labels, or to keep a model out. Kubemoot merges the two
into one **catalog**, published on each ModelServer, where every model carries labels: a
**size** (small under 12 billion parameters, medium up to 30 billion, large above), its
context window, and its abilities such as tool calling and reasoning. Speed is not a label:
calibration measures it per server, because the same model is fast on one accelerator and
slow on another.

A crew ships no Model objects and names no server. Its policy asks for what each phase needs
(tool calling is a hard need; a size and reasoning are wishes) and the scheduler matches that
against the catalog. Switching a model server from Ollama to vLLM, adding an accelerator, or
moving a model to another accelerator changes the catalog and nothing in the crew's namespace.
A crew that still ships Models of its own uses only those until it deletes them.

## Just-in-time scheduling

Scheduling happens in two steps. When an agent reconciles, the operator ranks the
`Model`s its phase may use. At each inference call, the agent runtime reads live
server state (which models are loaded, which accelerators have free slots and free memory)
from a shared store and decides which model and which accelerator serve that call. This
matters because accelerator inference, model loading, and pod scheduling all have unpredictable
latency: a static binding made at deploy time would be wrong as soon as load shifted.

Cold start is treated the same as warm start: if a model isn't resident yet, the
system waits on the state transition rather than failing or requiring a manual warm-up.

Kubernetes Dynamic Resource Allocation decides which device a model server pod gets at start;
Kubemoot's scheduler decides which server answers each call. See
[Dynamic Resource Allocation](../../architecture/scheduler/#dynamic-resource-allocation).

## Each engine is judged by what it does

Ollama loads a model on demand, so the scheduler asks whether the model fits an
accelerator's memory and whether a parallel slot is free. vLLM reserves its memory when
its server starts and batches requests, so for it the questions are different: does the
server host the model, and does the engine have room (no waiting requests, a key-value
cache that is not nearly full). The runtime asks the engine's own question for each
server, so one crew can use Ollama and vLLM servers side by side, and a model on a
vLLM server is placed without a memory total or a measured speed.

## How a model is chosen

**The operator ranks candidates.** For each phase of an agent (mulling and triage),
the operator matches the crew's scheduling policy (the one it names in `spec.schedulingPolicyRef`, else its archetype's default) against the labels of the models in the
cluster catalog. A rule's `require` constraints decide which models are allowed at all. Its `prefer` weights,
or the policy's `qualityBias` when the rule has no explicit preference (a `prefer` list or
`preferFaster`), give each allowed
model a **quality score**. The best model becomes the agent's **preferred model**, and
the operator hands the agent the whole ranked list, preferred model first.

A rule may also ask for the faster model with `preferFaster`. Speed is measured per server, because the same model is fast on one accelerator and slow on another, so the runtime applies it on each call: it adds up to that many points to each candidate in proportion to its measured speed relative to the fastest candidate, and prefers the best of the raised scores. A model nobody has measured gets no points. Triage uses its own candidate list the same way, and still never loads or unloads a model to make room.

**The runtime picks per call.** At each call the runtime works down this order and
takes the first that succeeds:

1. The preferred model, if an accelerator already has it loaded with a free slot.
2. Another candidate that an accelerator already has loaded with a free slot, if its quality
   score is within the **quality tolerance** of the preferred model's score. Using it
   costs no model load and evicts nothing, so it is preferred over loading the
   preferred model from scratch.
3. A candidate within the quality tolerance that another agent is loading right now:
   the call joins that copy instead of loading a second model.
4. The preferred model under the normal cost ranking: queue behind a loaded copy, or
   load it onto an accelerator with enough free memory.

If none of these has room, the agent waits (see below). The model a call actually ran
on is recorded on its signal as `metadata.model`, next to `metadata.server`.

### How a call is placed: quality, predicted completion, switch cost

The order above is the `algorithm` placement policy. The default, `learned`, uses the same
candidates and decides among them by measured time:

1. **Quality first.** The candidates are the preferred model and the alternatives within the
   quality tolerance of it. A model below that margin is never picked to save time.
2. **Predicted completion decides among them.** For each server that could take the call, the
   scheduler adds up the time the call would take there: the **switch cost** (nothing when the
   model is resident on that server, otherwise the time that server measured to make this
   model ready), the **wait** for a slot (from the requests the engine reports running and
   waiting), and the **generation time** (the tokens the agent's calls of this kind usually
   produce, over the measured generation speed). The soonest wins; the preferred model keeps a
   tie. So a model that is already resident beats a marginally better one that must be loaded,
   and a light call, such as a triage, goes to a slower device only when that device finishes
   it sooner.
3. **A switch must pay for itself.** Switching the model on an accelerator costs the load,
   and then the calls that wanted the model it displaced pay to bring it back. The scheduler
   makes a switch only when the time it saves over the calls expected in the near term (read
   from the recent call mix) is larger than that cost, and records its reason on the call
   (`kept <model> resident: switching to <model> would save 3.1s over ~1.0 calls against a 62.0s
   switch`). Two models that a discussion alternates between therefore stay where they are
   instead of trading places on every call. When a call has only one acceptable model, it gets
   that model; the guard never trades quality for speed.

**What survives an accelerator leaving.** What calibration measured is kept by model build and
accelerator class, not by server: the load time and the generation and prompt speed of a build on
a class of accelerator (its product and memory, as the server reports them). When an accelerator
goes away and comes back, or is replaced by another of the same class, serving the same build, the
operator restores those figures instead of measuring again, so placement has them at once; a
different class, or a build it never measured, is calibrated. The quality evidence is kept by
build as well. Neither forgets a model because the accelerator that ran it left.

With no measurement for the preferred model on a server, the `algorithm` order places the
call. Measurements come from [calibration](../../architecture/scheduler/#calibration), which
the operator runs for each server that has none, so a fresh install is measured before the
first question, never during it. Details, the guard's arithmetic and the `shadow` mode are in
[Placement policy](../../architecture/scheduler/#placement-policy).

### Measured quality per kind of work

Size is a starting guess. A model of medium size may fact-check far better than a large one, and
gather worse, so Kubemoot measures instead of assuming.

**What is measured.** A [fitness scenario](../../reference/crewfitnesssuite/#model-quality-evidence)
can declare the kind of work it tests (`TESTS fact-check`). For most kinds of work its own
deterministic assertions are the rule of rightness. Fact-checking is measured as fact-checking: a
scenario plants a wrong claim in a worker's finding, and the fact-checkers were right only when they
caught it. A right answer a worker produced alone gives a fact-checker no credit.
Each run records, for every model build that did that work in the run, one result: right or not.
A build is the model's weights (a repository, revision and quantization, or an Ollama tag and
digest), the same whichever server or accelerator serves them. A run in which no build is known
for that work records nothing and says so in its status.

**Where it is kept.** In the NATS KV bucket `kubemoot_model_quality`, one entry per build and
kind of work, key `<build id>.<work>`: the number of results, how many were right, when it was
last written, and the latest 20 results. It has no expiry. It is keyed by build and never by
server or accelerator, because accelerators come and go: when the server that hosted a build
leaves, the build keeps its evidence, and when a server brings the build back its evidence
applies at once.

**How it blends.** At each call the runtime scores every model an available server hosts, for
the call's kind of work. A model with no results keeps its size score. A model with results
gets `(1 - weight) x size + weight x measured`, where `measured` is the share of its results
that were right, scaled to the size score's range (0 up to the highest size score among the
candidates), and `weight` is `min(1, results / minResults)`. So measured quality takes over
gradually and fully at `minResults` results, 10 by default; a crew's `CrewSchedulingPolicy`
sets it with `spec.qualityEvidence.minResults`. The best blended score becomes the preferred
model, and the quality tolerance and the placement order above apply to the blended scores.
The runtime reads the bucket into a cache it refreshes every minute in the background, never per
call, and the operator's static candidate list is not touched: measured quality never moves into
the candidate list, so a server joining or leaving changes only which models are available.

**What a middling measurement means.** Measured quality is the share of results that were right, scaled against the *top* size score among the candidates, so it is not compared with the model's own size score. With the top size score at 100, a build that was right 6 of 12 times scores 50 at full weight, half the top, whatever its own size score was. A build with no results keeps its own size score, so a measured but mediocre build can rank below a similar build nobody has measured: with no evidence, Kubemoot does not assume the unmeasured one is bad, and a measurement that says "right half the time" counts against the build. A build that has no results is tried only by [exploration](#measured-quality-per-kind-of-work) and by deliberate fitness runs, which is how it earns a measured score.

**When the best is absent.** Only models an available server hosts are candidates. If the
build that reviews best is on no server now, the next best available build is used, by the
same evidence, and a build with no evidence keeps its size score.

**Exploration.** A model with too little evidence never gets any if it is never picked. So with a
small chance per call (`spec.qualityEvidence.exploreRate`, 0.05 by default, 0 turns it off), a call
whose kind of work is `gather` or `calculate`, work a peer reviews, is placed on the best-scored other model
with fewer than `minResults` results other than the one the ranking would pick, with that pick kept as the fallback. It does not need any build to have evidence, so it also runs when none has, which is how the first results come in. It is never done
for `answer`, `fact-check` or `triage`: those builds are compared in deliberate fitness runs, not on a
person's question. The draw is taken for the placement of a call; a call that waits for capacity and
is placed again draws again.

**Every pick says why.** The reason is logged and recorded with the placement's reason on the call
and the discussion receipt, in the form `model: <reason>; <placement reason>`:

| Reason | Meaning |
|--------|---------|
| `fact-check-measured+35 (n=12)` | The model's results for `fact-check` decided it: 35 points on the size score's range, from 12 results. |
| `fact-check-blend+77 (n=4 of 10)` | Fewer results than `minResults`: the blend of size and measurement, 77 points. |
| `size+50 (no evidence)` | The model has no results for this kind of work; its size score decided. |
| `explore` | The call was in the exploration draw and the model has too little evidence. |

A build can differ between two servers that serve the same model name; the runtime uses the build
the first ready server hosting the model publishes.

### The quality tolerance

The tolerance is **10 quality-score points** by default. A candidate qualifies when its
score is at most 10 points below the preferred model's score. How far apart models
score depends on the crew's policy:

- With `qualityBias`, each model's size contributes `large` = bias x 100,
  `small` = (1 - bias) x 100, and `medium` = 100 - |bias - 0.5| x 200. At a bias of `0.7`,
  that is large 70, medium 60, small 30: an agent whose preferred model is `large` may use a
  loaded `medium` model (10 points below) but never a `small` one (40 below). At `0.9` it
  is large 90, medium 20, small 10, so the agent stays on `large`. A bias of `0.3` mirrors
  this toward the small models. An agent that declares an ability (`reasoning`, `tool-calling`,
  `vision`) also earns 20 points for each such ability a model has, so it keeps a model with
  the ability unless an equal one is already loaded.
- A rule that sets `preferFaster` states its own preference, as one with `prefer` weights does:
  `qualityBias` and the ability points do not apply to it, so a rule that wants just the
  fastest model sets `preferFaster` and no `prefer`.
- With explicit `prefer` weights, the gap is the difference between the weights. Weights
  of 100 and 50 are 50 points apart, so the agent keeps the preferred model.
- Models that score the same (for example, no explicit preference, no `qualityBias`, and no
  size) are interchangeable.

To keep an agent on a particular model size, do one of these:

- Narrow the rule's `require` to that size (for example, `kubemoot.ai/size: large`).
  Models outside the selector are never candidates.
- Give the size an explicit `prefer` weight more than 10 points above the others, or set
  the capability's `qualityBias` strongly toward quality (0.8 or higher) or speed (0.2
  or lower).
- Set `KUBEMOOT_MODEL_CANDIDATE_TOLERANCE` on the agent (through
  `spec.deployment.env`). `0` allows only candidates that score the same as the
  preferred model.

## When every accelerator is busy

A accelerator has room for a call when the model is loaded there with a free slot, or when the
model fits in the accelerator's free memory next to the models already loaded. When no accelerator has
room, the scheduler compares two ways forward and takes the cheaper one:

- **Wait for a loaded copy.** If the requested model, or a candidate within the quality
  tolerance, is already loaded somewhere but busy, the scheduler estimates when that
  copy frees up, from the calls running on it and how long calls there usually take.
  Waiting needs no load and unloads nothing.
- **Unload idle models and load.** On an accelerator that could hold the model, the scheduler
  can unload models that are loaded but not in use. The cost is the time to load the
  requested model, plus, for each model unloaded, the time it would take to bring it
  back, weighted by how likely it is to be needed again soon. A large model is slow to
  reload, so unloading one that is still wanted is expensive.

The scheduler prefers waiting a short time for a model already loaded over unloading a
valuable one. It unloads only when the wait would cost more: a long queue on the busy
copy, or a model to unload that is small or that nobody needs.

### How it judges what is needed soon

Every crew's agents share one view of demand for each model:

- **Waiting**: agents waiting for an accelerator for that model right now. A model agents wait
  for is never unloaded unless every choice has agents waiting for it.
- **About to request**: agents a coordinator just selected for a discussion, which name
  the model among their candidates. They will call within seconds.
- **Recent use**: how often the model was called lately (older calls count less), and
  when it was last used.
- **Usual subcommittees**: which agents each crew tends to select together, and which
  models those agents use. This is a forecast; it only affects what to keep.

When it must unload, the scheduler picks the fewest models that make room, and among
those the least needed: no agents waiting first, then fewest about to request, then
least recent use, then longest unused. A model with a call in progress is never
unloaded.

### Waiting

When neither way forward helps right away, or waiting is the cheaper one, the agent
**waits for capacity**:

- It publishes a `waiting` signal once, naming the model it waits for. CrewForge, Homelab
  Pilot, and the discussion stream show it as "waiting for an accelerator with room for
  `<model>`".
- The wait is driven by state, not a timer. The agent tries again each time server
  state or the in-flight calls change: a call finishes and frees a slot, or another
  agent's unload frees memory. When a retry succeeds, the agent publishes `evaluating`
  and carries on as usual.
- A **safety limit** ends a wait that never gets capacity: the discussion's synthesis
  timeout by default (90 seconds), or `KUBEMOOT_DISCUSS_GPU_WAIT_LIMIT_SECONDS` on the
  agent. A wait also ends when the discussion itself ends. Either way the agent stands
  aside with the reason `accelerator-busy`. The limit is a safety net; the normal end of a wait
  is an accelerator with room.

If no accelerator in the cluster has enough memory to ever hold the model, waiting cannot help.
The agent stands aside at once with the reason `model-too-large`.

The context window is a second limit of the same kind. An engine does not reject a prompt
larger than its per-request context; it drops the oldest messages, the question among them.
When no accelerator gives a suitable model a context that holds the prompt, the agent stands aside
at once with the reason `prompt-too-large`. See
[Scheduler](../architecture/scheduler.md#the-context-window-is-a-hard-constraint).

## Planning when an agent is selected

Kubemoot plans an agent's model the moment the coordinator selects it for a
discussion, not when the agent finally calls. The selected agent will call within
seconds, so the scheduler places its first call right away: it picks the model and the
accelerator, reserves the capacity, and if the model is not loaded yet, starts loading it. The
load then runs while the agent triages the question and builds its prompt. When the
agent calls, it uses the planned accelerator, or plans again if the cluster changed meanwhile.
If the agent stands aside or the discussion ends first, the reservation is released.

A discussion's agents are placed together. Agents that can use the same model converge
on one loaded (or loading) copy instead of each loading their own, and this holds
across crews asking at the same time, because every plan and every reservation is
visible to all of them.

### No preloading or pinning

Kubemoot loads a model only for an agent that a coordinator has selected for a live
discussion. It never preloads a model because it might be needed, and it never pins a
model to an accelerator. Forecasts of demand only decide what to keep and where to load when an
agent actually needs an accelerator. A accelerator held for a guess starves the agent that actually asks
next.

## What the messages mean

| What you see | Meaning | What to do |
|---|---|---|
| `waiting` signal, "waiting for an accelerator with room for `<model>`" | Every accelerator that can hold the model is busy. The agent is queued on cluster state. | Nothing. It proceeds when capacity frees up. |
| `stand_aside` with reason `accelerator-busy` | The agent waited but no accelerator had room before the discussion ended or the safety limit passed. | Ask again when the cluster is quieter, add accelerator capacity, or add a smaller `Model` the policy can pick. |
| `stand_aside` with reason `model-too-large` | No accelerator in the cluster can hold the model. | Add a smaller `Model` that satisfies the rule, or an accelerator with more memory. |
| `stand_aside` with reason `prompt-too-large` | The prompt is larger than the per-request context every suitable server gives the model. | Raise `OLLAMA_CONTEXT_LENGTH` on a server (trading against `OLLAMA_NUM_PARALLEL`), or use a model with a larger context. |
| `stand_aside` with no reason | The agent had nothing to add. | Normal crew behavior. |
| Answer "This question could not be answered: no model server can serve this crew right now." | No ready model server offers any model, so no call could run. | Check the `ModelServer` objects: a server that is `Ready` and serves a model (see [No model name is built in](#no-model-name-is-built-in)). |

When no agent contributed and at least one of them could not get an accelerator, the crew's
answer says so instead of suggesting the crew lacks coverage:

> The crew's agents could not get an accelerator: every accelerator was busy with other work, so none of
> them could answer in time. This is the cluster's capacity, not the crew's design; ask
> again in a moment.

For `model-too-large` the answer names the model: "No accelerator in this cluster can hold the
model `<model>` this question needs; add a smaller Model or a larger accelerator." Either answer is
about cluster capacity. It does not mean the crew's agents, prompts, or tools are wrong.

## Several crews at once

All crews in a cluster share the same server state, reservations, and demand view,
so their calls account for each other.

- **Warm reuse across crews is expected.** A model one crew loaded serves another
  crew's calls on the same accelerator when that model is a candidate for both.
- **Unloading respects every crew.** A model another crew is waiting for, about to use,
  or uses often is the last to be unloaded.
- **Waits grow with load.** With more concurrent calls, slots fill and agents wait
  longer. A burst that outlasts the safety limit ends in `accelerator-busy` stand-asides.
- Fuller prediction across concurrent crews is ongoing work. The behavior above is what
  happens today; there is no cross-crew priority or fairness beyond the per-call
  choice, the demand view, and the wait.

### Example: two crews ask at once

A cluster has two accelerators. Accelerator 1 (32 GiB) has `qwen3:14b` loaded with one free slot.
Accelerator 2 (24 GiB) has `qwen3:8b` loaded and is busy with another crew's call. Two crews
ask a question at the same moment, and each coordinator selects its agents.

1. Crew A's analyst prefers `qwen3:32b` (bias 0.7: `qwen3:32b` scores 70, `qwen3:14b`
   60, `qwen3:8b` 30). `qwen3:32b` is not loaded anywhere. `qwen3:14b` is loaded on
   Accelerator 1 with a free slot and scores within 10 points, so the analyst's plan takes that
   slot the moment it is selected. No model loads.
2. Crew B's rules-keeper prefers `qwen3:14b` and has no candidate within tolerance.
   `qwen3:14b` is loaded on Accelerator 1, so its call queues behind the analyst's call on that
   copy instead of loading a second copy.
3. Crew B's researcher prefers `qwen3:32b` with a strong quality bias (0.9), so
   `qwen3:14b` (20 points below) is out of tolerance. `qwen3:32b` is not loaded, Accelerator 1
   has no free memory beside `qwen3:14b`, and Accelerator 2 is busy. The scheduler weighs its
   options on Accelerator 1:
   - While the analyst and the rules-keeper are using `qwen3:14b`, it cannot be
     unloaded. The researcher publishes `waiting`.
   - When their calls finish and no agent is waiting for or about to use `qwen3:14b`,
     unloading it is cheap: the researcher's retry unloads the idle `qwen3:14b` and
     loads `qwen3:32b` onto Accelerator 1.
   - If other agents are waiting for `qwen3:14b`, or were just selected to use it, it
     stays loaded, and the researcher keeps waiting until memory frees up elsewhere or
     the safety limit passes and it stands aside with `accelerator-busy`.

If no accelerator in the cluster could hold `qwen3:32b` at all, the researcher would have stood
aside with `model-too-large` without waiting.

The same comparison protects a large model from a small one's rush. If the researcher
had instead wanted `qwen3:14b` while Accelerator 1 held a warm `qwen3:32b` that crews use
regularly, and `qwen3:14b` were loaded on Accelerator 2 with one call about to finish, the
researcher would wait a few seconds for Accelerator 2 rather than unload `qwen3:32b`.

The models, servers, and tools a crew can use make up the realm, and the crew only asks
for capabilities. See [The realm and the crew](../the-realm-and-the-crew/).

## Which models to actually pick

Loose coupling decides *how* a model is bound. It does not decide *which* model belongs
in which role, or what fits the accelerator memory you have. For the selection framework - why
tool-calling fidelity outranks coding benchmarks, how to budget accelerator memory, why mixture-of-experts
models size by total parameters, and how to match model size to discussion role - see
[Choosing a Model](../choosing-a-model/).
