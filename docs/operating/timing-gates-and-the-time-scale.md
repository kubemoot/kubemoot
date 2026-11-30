---
title: "Timing Gates and the Time Scale"
description: "One cluster-wide factor that multiplies every test time gate, so the same tests judge a cluster fairly whatever accelerators it has."
weight: 8
---

## Timing gates and the time scale

A timing gate is a test limit on how long the crew or its models take: a crew has so long to
answer a question, a model so long to become available. The limits that ship with Kubemoot are
written for a reference platform: one 24 GB consumer accelerator and one 32 GB consumer
accelerator. On a cluster with less accelerator capacity the same crew answers more slowly for
no fault of its own, and on a cluster with more it answers faster. A test limit that is fair on
one is too tight or too loose on the other.

The time scale is the one number that fixes this. Every timing gate is a reference value
multiplied by the scale, so the tests keep their reference limits and the cluster owner turns
one knob for the topology the cluster has.

### What the scale multiplies

It multiplies the gates that measure the crew or its models:

| Where | Gate | Reference |
|-------|------|-----------|
| Integration smoke test | each crew answer, by the bus and by the queue | 480 seconds each |
| Model test | a Model becomes available | 180 seconds |
| EmbeddingModel test | an EmbeddingModel becomes available | 180 seconds |
| Agent tests | the Model an Agent uses becomes ready | 120 seconds |
| RAGSource tests | the EmbeddingModel becomes ready | 60 to 180 seconds |
| RAGSource tests | a RAGSource becomes ready after indexing | 180 seconds |
| kmctl end-to-end test | a new crew becomes Ready | 600 seconds |
| kmctl end-to-end test | the crew answers a question | 300 seconds |
| Fitness runs | every scenario limit (`MAX_DURATION` and each `within N seconds`) | as the scenario declares |

Each test prints what it applied, for example
`time scale 2: waiting up to 960s (reference 480s)`, so a log shows the limit that was in force.
The indexing job of a RAGSource and the other waits for objects to be created or removed are not
scaled. A scaled wait is never shorter than a tenth of its reference or 10 seconds, whichever is larger,
and never longer than the reference when the scale is 1 or less.

### What it does not multiply

The scale does not change how Kubemoot itself behaves. The operator's and the runtime's own
safety timeouts, including the moot's turn deadlines, are not scaled. Neither are waits for
infrastructure, such as an object being created or removed, or the operator taking the leader
lease. They do not measure the crew, and a slower accelerator does not make them slower.

### Setting it

Set the scale in the `KubemootConfig`, from the operator chart value `kubemootConfig.timeScale`,
as a decimal string from 0.001 to 1000. It defaults to `"1"`, the reference platform.

```yaml
kubemootConfig:
  timeScale: "2"
```

The fitness runs take the scale from the first of these that is set:

1. the run's own `spec.timeScale`
2. the suite's `spec.timeScale`
3. `spec.fitness.timeScale` of the `KubemootConfig`, which stays as a fitness-only override
4. `spec.timeScale` of the `KubemootConfig`
5. 1

The integration tests read `spec.timeScale` of the `KubemootConfig` named `default` when they
start. A value that is missing or not a decimal in range counts as 1, and the test says so in
its log. A `KubemootConfig` that cannot be read is tried twice; run by hand it then counts as 1
with a note, and in the Integration Test workflow and the test Jobs (`TIME_SCALE_REQUIRED=true`)
the run fails, since it cannot know its scale.

The Integration Test workflow allows its smoke wait at most 50 minutes inside a 60 minute job, so
it supports a scale up to about 2.9. For a larger scale it stops early and names the scale; raise
`timeout-minutes` and `MAX_SMOKE_WAIT` in `integration-test.yaml` with it.

### Choosing a value for your topology

Start from the reference and ask how much less capacity the models have. A cluster with one
accelerator where the reference had two, so the crew's models share it or load in turn, needs
about 2. A cluster with twice the capacity can use about 0.5 and so catches a crew that has
become slower. Run the tests, read the answer times in the log, and move the scale until the
gates sit comfortably above the times a healthy crew takes. A gate that a healthy crew only just
meets is a limit of the hardware, not a finding about the crew.

Fitness results record the scale they ran with, so two results compare only when their scales
match.

### Letting the cluster derive it: `auto`

Set `spec.timeScale` (or `spec.fitness.timeScale`, or a suite's or a run's own `spec.timeScale`) to
`auto` and the operator derives the number from what it measured:

```
scale = timeScaleReference / median generation speed of the models the ready servers offer
```

The speeds are the generation speeds calibration measured, one per model (the fastest server
that has it, since a call goes where it finishes soonest). A server that serves one fixed model
offers only that model; a server that is not ready offers none. The result is rounded to three
decimals and kept within 0.001 and 1000. `timeScaleReference` is the speed a scale of 1 stands
for, in tokens per second. Its default, 78, is the median of the speeds recorded on the reference
platform (an RTX 5090 and an RTX 4090): qwen3.8:27b 25, qwen3:32b 78 and qwen3:14b 100 tokens per
second. A cluster whose models generate at 39 tokens per second gets a scale of 2, and one at 156
gets 0.5.

```yaml
kubemootConfig:
  timeScale: auto
  timeScaleReference: 78
```

The operator publishes what it derived on the `KubemootConfig` status: `effectiveTimeScale` (the
scale in force cluster-wide), `autoTimeScale` (what `auto` resolves to now) and `timeScaleNote`.
It derives them again when a server's measured speeds change. Everything that needs the number
reads these fields:

- A fitness suite or run resolves `auto` once, when it starts, to a number, and records that
  number in its status and its realm exactly as it records a fixed scale, so a later change in the
  cluster's speeds never changes a run already planned and two results compare on their numbers.
- The integration tests read `status.effectiveTimeScale` when `spec.timeScale` is `auto` and
  print the operator's note; they do not compute it themselves.

The shell scripts resolve the scale once per run: the first resolve exports it as
`KUBEMOOT_TIME_SCALE_RESOLVED`, and every later resolve in that script, or in a script it starts,
uses the same value without reading the `KubemootConfig` again. A run therefore judges all its
gates on one scale even when the operator's derived value moves meanwhile. A failed read that
fails the run (`TIME_SCALE_REQUIRED=true`) latches nothing. To read afresh, unset the variable.

Until some model has a measured speed there is nothing to derive from: the scale is 1 and
`timeScaleNote` says so, and a test log shows the note. Calibration measures a new server before a
crew's first question, so this lasts until the first calibration ends. A derived scale held to a
bound says so in the note, which usually means a model is stalled or a reference is mistyped.
