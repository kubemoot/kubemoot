/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CrewFitnessSuiteSpec defines a fitness suite — a set of scripts to run
// N times against a crew. The reconciler creates one CrewFitness CR per
// (script × iteration) pair serially (or up to spec.concurrency in
// parallel), harvests their results, and aggregates into an XLSX artifact
// written to the NATS Object Store bucket {@code kubemoot_fitness_artifacts}.
// +kubebuilder:validation:XValidation:rule="has(self.rejudge) == has(oldSelf.rejudge) && (!has(self.rejudge) || self.rejudge == oldSelf.rejudge)",message="spec.rejudge is immutable: set it when the suite is created"
// +kubebuilder:validation:XValidation:rule="has(self.tier) == has(oldSelf.tier) && (!has(self.tier) || self.tier == oldSelf.tier)",message="spec.tier is immutable: set it when the suite is created"
// +kubebuilder:validation:XValidation:rule="(has(self.scripts) && size(self.scripts) > 0) || has(self.tier)",message="spec.scripts must list at least one script, or spec.tier must name a tier to resolve them from the crew's scenarios"
// +kubebuilder:validation:XValidation:rule="!(has(self.tier) && has(self.rejudge))",message="spec.tier and spec.rejudge are mutually exclusive: a re-judge scores the scripts it names"
type CrewFitnessSuiteSpec struct {
	// CrewRef references the Crew CR in the same namespace that the
	// suite runs against. Required.
	// +kubebuilder:validation:Required
	CrewRef string `json:"crewRef"`

	// Description is a human-readable statement of the suite's purpose
	// and scope (e.g. "26-scenario READ-query baseline across all four
	// homelab layers"). Surfaced on the dashboard suite row/detail and
	// as a header line in the XLSX Overview tab. Optional.
	// +optional
	Description string `json:"description,omitempty"`

	// Iterations is how many times each script is executed. Total
	// CrewFitness CRs created is len(Scripts) × Iterations. Required.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Minimum=1
	Iterations int32 `json:"iterations"`

	// Scripts is the ordered list of fitness scripts to execute.
	// Each entry mirrors the CrewFitness spec's testRef/testContent/
	// configMapRef triad — exactly one source must be set per entry.
	// Required unless spec.tier is set; with spec.tier the operator
	// writes the scripts it resolves here when the suite starts, so the
	// suite keeps the text it ran even if the crew's scenarios change
	// later.
	// +optional
	Scripts []SuiteScript `json:"scripts,omitempty"`

	// Tier selects the scripts from the crew's own scenarios instead of
	// listing them: smoke, standard, or full. When the suite starts, the
	// operator reads the ConfigMap <crewRef>-fitness in the suite's
	// namespace (the scenarios the crew chart ships), keeps the scenarios
	// that name the tier in their TIERS constant (every scenario for full),
	// adds the general-question scenarios Kubemoot ships for every crew, and
	// records the tier and the scenario names in status.tier. Do not
	// set spec.scripts together with spec.tier. Immutable. Optional; absent
	// means the suite runs exactly the scripts it lists.
	// +optional
	Tier FitnessTier `json:"tier,omitempty"`

	// Concurrency is the max number of CrewFitness CRs the reconciler
	// runs in parallel. Default 1 (strictly serial). Keep at 1 for
	// baseline measurements — concurrent runs share the same crew and
	// the same Ollama servers, so parallel iterations measure
	// contention more than scenario behaviour.
	// +optional
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	Concurrency int32 `json:"concurrency,omitempty"`

	// PerIterationTimeout is a safety net: the wall-clock limit for a single
	// iteration's CrewFitness CR, multiplied by the time scale. An iteration still
	// running past it is stopped (its Job is deleted) and recorded as an Error that
	// says it timed out and names the limit; the suite moves on. A normal iteration
	// ends at the scenario's own MAX_DURATION and never reaches it. Default 10m.
	// +optional
	// +kubebuilder:default="10m"
	PerIterationTimeout *metav1.Duration `json:"perIterationTimeout,omitempty"`

	// TimeScale multiplies every time gate of the scenario: its MAX_DURATION and each
	// "within N seconds" assertion. The scenario keeps its reference limits; the
	// scale lets the same scenario test fairly on a slow single accelerator (a
	// scale above 1) and on a large cluster (a scale below 1). A decimal string
	// such as "2.5", or "auto" for the scale the operator derives from the measured
	// generation speeds (KubemootConfig status.autoTimeScale); zero, negative and
	// other non-numeric values are rejected. Empty
	// means the cluster default (spec.fitness.timeScale of the KubemootConfig),
	// and "1" when that is unset. Every run of the suite gets the scale the suite resolved when it started (status.timeScale).
	// +optional
	// +kubebuilder:validation:MaxLength=16
	// +kubebuilder:validation:Pattern=`^(auto|0*[1-9][0-9]*(\.[0-9]+)?|0+\.[0-9]{0,2}[1-9][0-9]*)$`
	TimeScale string `json:"timeScale,omitempty"`

	// ArtifactRetention is the NATS Object Store TTL for the produced
	// XLSX, used only when the suite's write creates the shared bucket. The
	// bucket is shared by every suite and the install creates it with the
	// chart's limit (nats.stores.fitnessArtifacts), so an existing bucket
	// keeps that limit whatever this says. After the bucket's age the
	// artifact is auto-deleted; the CrewFitnessSuite CR's status.artifactRef
	// will still reference the (now-missing) object; downloads will 404 cleanly.
	// Default 168h (7 days).
	// +optional
	// +kubebuilder:default="168h"
	ArtifactRetention *metav1.Duration `json:"artifactRetention,omitempty"`

	// SandboxReadRole is the ClusterRole bound, in the sandbox namespace of each trial whose scenario
	// declares a SETUP, to the ServiceAccounts of the crew's agents and MCP servers. Empty means the
	// built-in "view". Each trial gets it as spec.sandboxReadRole.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	SandboxReadRole string `json:"sandboxReadRole,omitempty"`

	// PurgeMemory clears the target crew's working memory before the run so the
	// suite starts from a clean state (results aren't biased by facts the crew
	// learned in earlier runs). TrialIsolation decides whether it also clears
	// between trials. False leaves the crew's memory alone for the whole run.
	// Defaults to true.
	// +optional
	// +kubebuilder:default=true
	PurgeMemory *bool `json:"purgeMemory,omitempty"`

	// TrialIsolation sets whether the trials of a scenario share crew memory.
	// PerTrial (default) clears the crew's working memory before every trial, so
	// a fact the crew learns in one trial cannot help the next; it runs the
	// trials one at a time whatever spec.concurrency says. PerSuite clears it
	// once before the first trial, so later trials can build on earlier ones:
	// use it to measure learning. It has no effect when purgeMemory is false.
	// +optional
	// +kubebuilder:default=PerTrial
	TrialIsolation FitnessTrialIsolation `json:"trialIsolation,omitempty"`

	// Purpose says what the suite is for: Capability suites start low and leave
	// room to improve; Regression suites sit near 100% and catch breakage. A
	// regression suite counts its scenarios below 100% in
	// status.consistency.regressions. Optional; absent means unclassified.
	// +optional
	Purpose FitnessSuitePurpose `json:"purpose,omitempty"`

	// Suspend pauses the suite between iterations. While true, no new
	// iteration starts; any iteration already running finishes and its result
	// is kept. The phase becomes Paused once nothing is in flight. Setting it
	// back to false resumes the suite at the next unscheduled iteration.
	// Ignored once the suite is terminal. Default false.
	// +optional
	// +kubebuilder:default=false
	Suspend bool `json:"suspend,omitempty"`

	// Cancel stops the suite. When true, the operator deletes any iteration
	// still in flight (its Job follows through owner refs), starts no new
	// iteration, and moves the suite to the terminal Cancelled phase with
	// completedAt set. Results of completed iterations are kept and written
	// to the XLSX, which is marked partial; the deferred judge is skipped.
	// Cancel takes precedence over Suspend and cannot be undone. Ignored once
	// the suite is terminal. Default false.
	// +optional
	// +kubebuilder:default=false
	Cancel bool `json:"cancel,omitempty"`

	// SkipToolSmoke skips the MCP tool smoke that runs first in every suite. By
	// default the operator lists the tools of each MCPServer in the suite's
	// namespace through the crew's MCP gateway and calls each tool that declares
	// spec.smokeInputs; when any tool fails, the suite ends in phase
	// ToolSmokeFailed before any model runs. Default false.
	// +optional
	// +kubebuilder:default=false
	SkipToolSmoke bool `json:"skipToolSmoke,omitempty"`

	// Rejudge makes this suite a judge-only pass over an earlier run. When set,
	// the suite runs no iterations and asks the crew nothing: it copies the
	// source run's per-scenario transcripts, re-evaluates their assertions
	// against THIS suite's scripts (matched by testRef), and the deferred judge
	// scores the saved answers against this suite's references. Iterations,
	// concurrency, purgeMemory and suspend do not apply. Scenarios of this suite
	// with no transcript in the source are listed in status.rejudge.notInSource
	// and not scored; source scenarios missing from this suite are ignored.
	// Optional; set at creation and immutable afterwards.
	// +optional
	Rejudge *RejudgeSource `json:"rejudge,omitempty"`
}

// FitnessTier names how much of a crew's fitness suite a run covers.
// +kubebuilder:validation:Enum=smoke;standard;full
type FitnessTier string

const (
	// FitnessTierSmoke is the few scenarios that together exercise every call
	// path (triage, tool loop, simple calls, thinking on and off, each model and
	// provider in use). It checks call plumbing, not answer quality.
	FitnessTierSmoke FitnessTier = "smoke"
	// FitnessTierStandard is the scenarios a change to crew behavior is gated on.
	FitnessTierStandard FitnessTier = "standard"
	// FitnessTierFull is every scenario the crew ships, tagged or not.
	FitnessTierFull FitnessTier = "full"
)

// TierScenariosConstant is the ADL constant a scenario uses to name the tiers
// it belongs to: DEFINE CONST TIERS AS "smoke standard". Full needs no label.
const TierScenariosConstant = "TIERS"

// FitnessTrialIsolation is how far apart a suite keeps its trials.
// +kubebuilder:validation:Enum=PerTrial;PerSuite
type FitnessTrialIsolation string

const (
	// FitnessTrialIsolationPerTrial clears crew memory before every trial.
	FitnessTrialIsolationPerTrial FitnessTrialIsolation = "PerTrial"
	// FitnessTrialIsolationPerSuite clears crew memory once, before the first trial.
	FitnessTrialIsolationPerSuite FitnessTrialIsolation = "PerSuite"
)

// FitnessSuitePurpose classifies a suite as a capability or a regression suite.
// +kubebuilder:validation:Enum=Capability;Regression
type FitnessSuitePurpose string

const (
	// FitnessSuitePurposeCapability: scenarios start low and leave room to improve.
	FitnessSuitePurposeCapability FitnessSuitePurpose = "Capability"
	// FitnessSuitePurposeRegression: scenarios sit near 100% and catch breakage.
	FitnessSuitePurposeRegression FitnessSuitePurpose = "Regression"
)

// RejudgeSource names the earlier run a re-judge suite scores again.
type RejudgeSource struct {
	// Suite is the source CrewFitnessSuite, in the same namespace. It must be
	// Completed and must still exist: deleting a suite purges its transcripts.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Suite string `json:"suite"`

	// RunID is the source run to re-judge; it must equal the source suite's
	// status.runId.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	RunID string `json:"runId"`
}

// RejudgeStatus reports what a re-judge suite took from its source run.
type RejudgeStatus struct {
	// Source is the run that was re-judged.
	Source RejudgeSource `json:"source"`

	// Transcripts is the number of source transcripts copied into this run.
	Transcripts int32 `json:"transcripts"`

	// NotInSource lists this suite's scenarios (testRef) that have no
	// transcript in the source run. They are not scored.
	// +optional
	NotInSource []string `json:"notInSource,omitempty"`
}

// SuiteScript is one entry in a suite — mirrors the CrewFitness spec's
// test source fields. Exactly one of TestContent or ConfigMapRef must be
// set; TestRef is the friendly name used as a column value and as part
// of the per-iteration CrewFitness CR's name.
type SuiteScript struct {
	// TestRef is the script's friendly name (e.g. "gpu-utilization-live").
	// Used as a column value in the XLSX and as part of the per-iteration
	// CrewFitness CR's name.
	// +kubebuilder:validation:Required
	TestRef string `json:"testRef"`

	// TestContent is the raw ADL script. When set, the per-iteration
	// CrewFitness CR is created with this content inline. Mutually
	// exclusive with ConfigMapRef.
	// +optional
	TestContent string `json:"testContent,omitempty"`

	// ConfigMapRef references an existing ConfigMap whose data key
	// {@code <TestRef>.adl} (or matching key) holds the script. Mutually
	// exclusive with TestContent.
	// +optional
	ConfigMapRef string `json:"configMapRef,omitempty"`
}

// CrewFitnessSuitePhase is the lifecycle phase of a suite run.
type CrewFitnessSuitePhase string

const (
	CrewFitnessSuitePhasePending   CrewFitnessSuitePhase = "Pending"
	CrewFitnessSuitePhaseRunning   CrewFitnessSuitePhase = "Running"
	CrewFitnessSuitePhaseCompleted CrewFitnessSuitePhase = "Completed"
	CrewFitnessSuitePhaseFailed    CrewFitnessSuitePhase = "Failed"
	CrewFitnessSuitePhaseError     CrewFitnessSuitePhase = "Error"
	// CrewFitnessSuitePhasePaused: spec.suspend is true and no iteration is
	// in flight. Not terminal; clearing spec.suspend returns to Running.
	CrewFitnessSuitePhasePaused CrewFitnessSuitePhase = "Paused"
	// CrewFitnessSuitePhaseCancelled: spec.cancel stopped the suite before
	// every iteration ran. Terminal; the XLSX holds the completed iterations
	// and is marked partial.
	CrewFitnessSuitePhaseCancelled CrewFitnessSuitePhase = "Cancelled"
	// CrewFitnessSuitePhaseToolSmokeFailed: the tool smoke found a failing MCP
	// tool, so the suite stopped before any model ran. Terminal and final:
	// status.toolSmoke names each failure; fix the tool and create a new suite.
	// No artifact is written.
	CrewFitnessSuitePhaseToolSmokeFailed CrewFitnessSuitePhase = "ToolSmokeFailed"
)

// SuiteArtifactRef points to the XLSX object the reconciler wrote to the
// NATS Object Store on suite completion.
type SuiteArtifactRef struct {
	// Bucket is the NATS Object Store bucket. Always
	// {@code kubemoot_fitness_artifacts} in v1.
	Bucket string `json:"bucket"`

	// ObjectKey is the bucket-relative key:
	// {@code <namespace>/<suite-name>/<runId>.xlsx}.
	ObjectKey string `json:"objectKey"`

	// SizeBytes of the XLSX object. Reported by the operator for
	// dashboard pre-fetch sizing; not load-bearing.
	// +optional
	SizeBytes int64 `json:"sizeBytes,omitempty"`
}

// Status size bounds. A suite's status lives in etcd with the rest of the
// object, so every list here is capped. At MaxStatusScenarios entries with
// typical names (about 30 characters) and full reasons, status.judge.scores
// and status.scenarios add about 125 KiB; even at the field maximums (names of
// 253 bytes, reasons of 200 4-byte characters) they stay under 450 KiB, well
// below the 1 MiB an object should stay under in etcd.
const (
	// MaxStatusScenarios caps status.judge.scores and status.scenarios. The
	// first MaxStatusScenarios distinct testRefs in spec order are listed;
	// aggregate counts (judged, total, mean, zeros, judgedAnswers, answerMean,
	// fabrications) cover every scenario.
	MaxStatusScenarios = 300
	// MaxStatusNameLength caps a scenario name in status, in bytes; the
	// operator cuts a longer testRef on a character boundary.
	MaxStatusNameLength = 253
	// MaxJudgeReasonLength caps a judge reason in status, in characters. The
	// full reason stays in the object store checkpoint.
	MaxJudgeReasonLength = 200

	// MaxFailureReasonLength caps a scenario's failureReason in status, in
	// characters. The full assertion messages stay in the transcripts.
	MaxFailureReasonLength = 160
)

// FitnessJudgePhase is where the deferred judge pass of a suite run stands.
// +kubebuilder:validation:Enum=Pending;Judging;Complete;Skipped
type FitnessJudgePhase string

const (
	// FitnessJudgePhasePending: the run has not finished; the judge waits for it.
	FitnessJudgePhasePending FitnessJudgePhase = "Pending"
	// FitnessJudgePhaseJudging: the run finished and the judge is scoring it.
	FitnessJudgePhaseJudging FitnessJudgePhase = "Judging"
	// FitnessJudgePhaseComplete: the pass is over. Every judgeable scenario has
	// a score or is listed under status.judge.unjudged.
	FitnessJudgePhaseComplete FitnessJudgePhase = "Complete"
	// FitnessJudgePhaseSkipped: the suite was cancelled; the judge does not run.
	FitnessJudgePhaseSkipped FitnessJudgePhase = "Skipped"
)

// FitnessJudgeScore is the judge's verdict on one scenario.
type FitnessJudgeScore struct {
	// Scenario is the script's testRef.
	// +kubebuilder:validation:MaxLength=253
	Scenario string `json:"scenario"`

	// Score is the scenario's answer quality, 0 to 100, rounded: the mean of
	// the judge's per-answer scores, with consensus-gated iterations counting 0.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	Score int32 `json:"score"`

	// Reason is the judge's rationale on one line, cut to 200 characters.
	// +optional
	// +kubebuilder:validation:MaxLength=200
	Reason string `json:"reason,omitempty"`

	// Answers is how many iterations of the scenario were scored, consensus-gated
	// ones included. The score of each iteration is in the judge checkpoint in
	// the object store, not here.
	// +optional
	Answers int32 `json:"answers,omitempty"`

	// Gated is how many of the scenario's iterations failed the consensus floor
	// or returned an empty answer and so scored 0 without a judge call.
	// +optional
	Gated int32 `json:"gated,omitempty"`

	// Fabrications is how many of the scenario's answers the judge flagged as
	// fabricated.
	// +optional
	Fabrications int32 `json:"fabrications,omitempty"`
}

// FitnessJudgeUnjudged is a scenario the judge gave up on, with the reason.
type FitnessJudgeUnjudged struct {
	// Scenario is the script's testRef.
	// +kubebuilder:validation:MaxLength=253
	Scenario string `json:"scenario"`

	// Reason says why the scenario has no score: its comparison document does
	// not fit the judge's context window, or the judge failed on every
	// attempt. One line, cut to 200 characters.
	// +optional
	// +kubebuilder:validation:MaxLength=200
	Reason string `json:"reason,omitempty"`
}

// FitnessJudgeStatus summarizes the deferred judge pass over a suite run. It is
// written as each scenario is scored and once more at completion, so a reader
// sees progress without reaching the object store, where the full checkpoint
// (scores and untruncated reasons) stays.
type FitnessJudgeStatus struct {
	// Phase is where the judge pass stands.
	Phase FitnessJudgePhase `json:"phase"`

	// Judged is the number of scenarios scored so far. Unjudged scenarios are
	// not counted.
	// +optional
	Judged int32 `json:"judged,omitempty"`

	// Total is the number of scenarios the judge has to score (judged plus
	// unjudged plus those still pending): those with a DEFER assertion and at
	// least one transcript. It is 0 until the pass
	// starts and stays 0 for a run with nothing to judge.
	// +optional
	Total int32 `json:"total,omitempty"`

	// Mean is the mean scenario score, 0 to 100, rounded, over the scenarios
	// judged so far. Absent until a scenario is judged.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	Mean *int32 `json:"mean,omitempty"`

	// Zeros is the number of judged scenarios that scored 0.
	// +optional
	Zeros int32 `json:"zeros,omitempty"`

	// JudgedAnswers is the number of iterations scored so far, over every judged
	// scenario, consensus-gated iterations included (they score 0). Judged
	// counts scenarios; this counts the answers behind them.
	// +optional
	JudgedAnswers int32 `json:"judgedAnswers,omitempty"`

	// AnswerMean is the mean score of the judged iterations, 0 to 100, rounded:
	// every iteration counts once, whichever scenario it belongs to. Mean is the
	// mean of the scenario scores. Absent until an iteration is judged, and when a
	// judged scenario has no per-answer record (a run judged before answers were
	// kept).
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	AnswerMean *int32 `json:"answerMean,omitempty"`

	// Fabrications is the number of judged answers the judge flagged as
	// fabricated, over every judged scenario.
	// +optional
	Fabrications int32 `json:"fabrications,omitempty"`

	// CompletedAt is when the operator recorded the pass as complete.
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`

	// Scores lists each judged scenario in spec order, capped at 300 entries.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=300
	Scores []FitnessJudgeScore `json:"scores,omitempty"`

	// Unjudged lists the scenarios the judge could not score, in spec order,
	// capped at 300 entries. A scenario is unjudged at once when its input does
	// not fit the judge's context window, and after a fixed number of failed
	// attempts otherwise. The phase still ends at Complete and the mean covers
	// the judged scenarios only.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=300
	Unjudged []FitnessJudgeUnjudged `json:"unjudged,omitempty"`
}

// ScenarioLimits are the time gates of one scenario as this run applies them: the
// limits the scenario declares, multiplied by the run's time scale.
type ScenarioLimits struct {
	// MaxDuration is the longest the discussion may run: the scenario's
	// MAX_DURATION (or the default when it declares none) times the time scale.
	MaxDuration metav1.Duration `json:"maxDuration"`

	// ReferenceMaxDuration is the MAX_DURATION the scenario declares, before scaling.
	ReferenceMaxDuration metav1.Duration `json:"referenceMaxDuration"`

	// WithinSeconds lists the scaled seconds of each "within N seconds" assertion,
	// in the order the scenario declares them.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=50
	WithinSeconds []int32 `json:"withinSeconds,omitempty"`
}

// SuiteScenarioResult rolls up the finished iterations of one scenario.
type SuiteScenarioResult struct {
	// Name is the script's testRef.
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// Limits are the scenario's time gates with the run's time scale applied. Set
	// when the run starts; absent when the scenario text could not be read then.
	// +optional
	Limits *ScenarioLimits `json:"limits,omitempty"`

	// Iterations is how many iterations of this scenario finished.
	// +optional
	Iterations int32 `json:"iterations,omitempty"`

	// Passed, Failed and Errored break Iterations down by outcome.
	// +optional
	Passed int32 `json:"passed,omitempty"`
	// +optional
	Failed int32 `json:"failed,omitempty"`
	// +optional
	Errored int32 `json:"errored,omitempty"`

	// MeanDurationMs is the mean wall-clock duration of the finished iterations.
	// +optional
	MeanDurationMs int64 `json:"meanDurationMs,omitempty"`

	// AssertionsPassed and AssertionsTotal sum the assertion results of the
	// finished iterations.
	// +optional
	AssertionsPassed int32 `json:"assertionsPassed,omitempty"`
	// +optional
	AssertionsTotal int32 `json:"assertionsTotal,omitempty"`

	// FailureReason says in one line why a trial of this scenario did not pass
	// its gates: the message of the first failed assertion of the first failed
	// trial, or the error of the first errored one, cut to 160 characters. Absent
	// when every finished trial passed. It explains passed and failed above; it
	// is not the judge's score, which is in status.judge.scores.
	// +optional
	// +kubebuilder:validation:MaxLength=160
	FailureReason string `json:"failureReason,omitempty"`

	// InventedNameRuns counts the finished iterations whose answer named a
	// resource that no tool result of the run held. It is a flag: no score or
	// verdict reads it. The names are in the XLSX Runs sheet.
	// +optional
	InventedNameRuns int32 `json:"inventedNameRuns,omitempty"`

	// Tests is the kind of work the scenario declares it tests (gather,
	// calculate, fact-check, answer or triage); absent when it declares none. Its own
	// assertions are the rule of rightness for that work.
	// +optional
	// +kubebuilder:validation:MaxLength=32
	Tests string `json:"tests,omitempty"`

	// QualityRecorded counts the finished iterations that wrote a result to the
	// model quality evidence (the kubemoot_model_quality bucket).
	// +optional
	QualityRecorded int32 `json:"qualityRecorded,omitempty"`

	// QualityUnrecorded counts the finished iterations of a scenario that declares
	// the work it tests but wrote nothing, because no model build was known for
	// that work in the run. The CrewFitness status of an iteration says why while
	// it exists; the transcript keeps the reason.
	// +optional
	QualityUnrecorded int32 `json:"qualityUnrecorded,omitempty"`

	// PassRate is the share of the finished trials that passed, 0 to 100,
	// rounded. Absent until a trial finishes.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	PassRate *int32 `json:"passRate,omitempty"`

	// AllPassed is the observed fact: true when every finished trial of this
	// scenario passed. Absent until a trial finishes.
	// +optional
	AllPassed *bool `json:"allPassed,omitempty"`

	// PassAllK is an estimate of the chance that all k trials pass, 0 to 100, rounded: the
	// per-trial pass rate raised to k, where k is the number of finished trials
	// of this scenario. At 75% per trial and three trials it is about 42%. It
	// falls fast as k grows, so it is the number to read for a crew people rely
	// on. Absent until a trial finishes.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	PassAllK *int32 `json:"passAllK,omitempty"`

	// CheckScenario is true when at least three trials finished and none passed.
	// A scenario that never passes usually has a broken script or reference, not
	// an incapable crew: read the transcripts before judging the crew.
	// +optional
	CheckScenario bool `json:"checkScenario,omitempty"`
}

// SuiteConsistency summarizes how reliably the scenarios of a run pass, beside
// the mean quality in status.judge.
type SuiteConsistency struct {
	// MeanPassAllK is the mean of the scenarios' passAllK, 0 to 100, rounded,
	// over the scenarios with a finished trial.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	MeanPassAllK *int32 `json:"meanPassAllK,omitempty"`

	// ScenariosToCheck counts the scenarios flagged checkScenario.
	// +optional
	ScenariosToCheck int32 `json:"scenariosToCheck,omitempty"`

	// Regressions counts the scenarios below a 100% pass rate. It is set only
	// when spec.purpose is Regression.
	// +optional
	Regressions *int32 `json:"regressions,omitempty"`
}

// ConditionToolSmoke reports the tool smoke that runs first in a suite. True with
// reason ToolSmokePassed, ToolSmokeSkipped or ToolSmokeNoServers lets the suite
// go on; False with reason ToolSmokeFailed ends it.
const ConditionToolSmoke = "ToolSmoke"

// Reasons of the ToolSmoke condition.
const (
	ToolSmokeReasonPassed    = "ToolSmokePassed"
	ToolSmokeReasonFailed    = "ToolSmokeFailed"
	ToolSmokeReasonSkipped   = "ToolSmokeSkipped"
	ToolSmokeReasonNoServers = "ToolSmokeNoServers"
)

// MaxToolSmokeResults caps status.toolSmoke.results; failures are kept first.
const MaxToolSmokeResults = 200

// ToolSmokeResult is the outcome for one tool of one MCPServer.
type ToolSmokeResult struct {
	// Server is the MCPServer the tool belongs to.
	Server string `json:"server"`

	// Tool is the tool name; "tools/list" for a failure that is the server's
	// (or the gateway's) rather than one tool's.
	Tool string `json:"tool"`

	// Invoked is true when the smoke called the tool; false when it only checked
	// that the tool is listed.
	Invoked bool `json:"invoked"`

	// Passed is true when the tool is listed and, if invoked, returned a non-error
	// response in time.
	Passed bool `json:"passed"`

	// Error says why the tool failed. Empty when it passed.
	// +optional
	// +kubebuilder:validation:MaxLength=400
	Error string `json:"error,omitempty"`

	// DurationMs is how long the call took; 0 for a tool that was not invoked.
	DurationMs int64 `json:"durationMs"`
}

// ToolSmokeStatus is the table the tool smoke produced.
type ToolSmokeStatus struct {
	// Passed is true when no tool failed.
	Passed bool `json:"passed"`

	// Failures counts the failed tools, including any cut from results.
	Failures int32 `json:"failures"`

	// Results has one row per tool, failures first, capped at 200 rows.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=200
	Results []ToolSmokeResult `json:"results,omitempty"`
}

// ConditionTrialsIndependent reports whether the trials of a suite ran without
// sharing crew memory. Its reason says why when they did not.
const ConditionTrialsIndependent = "TrialsIndependent"

// CrewFitnessSuiteStatus reflects the observed state of a suite run.
type CrewFitnessSuiteStatus struct {
	// Phase is the lifecycle phase.
	Phase CrewFitnessSuitePhase `json:"phase,omitempty"`

	// RunID identifies this suite execution; set on transition to
	// Running. Used as the trailing path segment of the artifact key.
	// +optional
	RunID string `json:"runId,omitempty"`

	// TimeScale is the effective time scale of this run, resolved when it started:
	// spec.timeScale, else the cluster default, else "1". Every run of the suite
	// uses it, so a change to the spec or the cluster default mid-run does not
	// reach runs already planned. It is also recorded in status.realm.
	// +optional
	TimeScale string `json:"timeScale,omitempty"`

	// CrewRevision is the identity of the crew's newest revision (its status.revisions[0]: the revision,
	// the deployed-at stamp and the crew version, joined by "|") when the suite started. A baseline is of
	// this revision: when the crew's current revision differs, the baseline is stale. Empty for a crew
	// that records no revision.
	// +optional
	CrewRevision string `json:"crewRevision,omitempty"`

	// StartedAt records when the reconciler began iteration scheduling.
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`

	// CompletedAt records when the last iteration reached a terminal
	// phase (Passed/Failed/Error), or when the suite was cancelled.
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`

	// IterationsTotal is len(spec.scripts) × spec.iterations.
	IterationsTotal int32 `json:"iterationsTotal,omitempty"`

	// IterationsCompleted is the number of per-iteration CrewFitness
	// CRs that have reached a terminal phase (any outcome). Increments
	// monotonically up to IterationsTotal.
	IterationsCompleted int32 `json:"iterationsCompleted,omitempty"`

	// Passed / Failed / Errored break down IterationsCompleted by
	// outcome.
	Passed  int32 `json:"passed,omitempty"`
	Failed  int32 `json:"failed,omitempty"`
	Errored int32 `json:"errored,omitempty"`

	// ArtifactRef is set when the XLSX has been written to the NATS
	// Object Store. Populated only on terminal phase
	// (Completed/Failed/Cancelled).
	// +optional
	ArtifactRef *SuiteArtifactRef `json:"artifactRef,omitempty"`

	// Error provides details when Phase is Error.
	// +optional
	Error string `json:"error,omitempty"`

	// Rejudge is set on a re-judge suite (spec.rejudge) once its source
	// transcripts are copied.
	// +optional
	Rejudge *RejudgeStatus `json:"rejudge,omitempty"`

	// Scenarios rolls up the finished iterations per scenario, in spec order,
	// capped at 300 entries. It is kept after the per-iteration CrewFitness
	// objects are removed. The transcripts stay in the object store.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=300
	Scenarios []SuiteScenarioResult `json:"scenarios,omitempty"`

	// Consistency summarizes pass^k across the scenarios in status.scenarios.
	// +optional
	Consistency *SuiteConsistency `json:"consistency,omitempty"`

	// Realm records what the run ran on: model servers and models, accelerator
	// capability, versions, agent pod resources, and concurrent activity, at the
	// start and at the end. Compare it before comparing two runs.
	// +optional
	Realm *FitnessRealm `json:"realm,omitempty"`

	// ToolSmoke is the result of the MCP tool smoke that runs before any
	// scenario. Absent when spec.skipToolSmoke is true.
	// +optional
	ToolSmoke *ToolSmokeStatus `json:"toolSmoke,omitempty"`

	// Judge reports the deferred judge pass over this run. Absent when no
	// artifact store is configured.
	// +optional
	Judge *FitnessJudgeStatus `json:"judge,omitempty"`

	// Tier records the tier the suite resolved its scripts from and the
	// scenarios it chose. Absent when spec.tier is not set.
	// +optional
	Tier *SuiteTierStatus `json:"tier,omitempty"`

	// PathCoverage says which call paths the run exercised, read from the
	// placement records of its own transcripts, so a path the run never took
	// shows as a gap instead of being assumed. Set once the run is terminal.
	// +optional
	PathCoverage *PathCoverage `json:"pathCoverage,omitempty"`

	// Conditions represent the latest available observations.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// SuiteTierStatus is what spec.tier resolved to.
type SuiteTierStatus struct {
	// Name is the tier, as spec.tier named it.
	Name FitnessTier `json:"name"`

	// Source is the ConfigMap the scenarios were read from.
	Source string `json:"source"`

	// Scenarios lists the chosen scenarios (testRef) in the order they run,
	// capped at 300 entries.
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=300
	Scenarios []string `json:"scenarios"`

	// Available is how many scenarios the ConfigMap held. Scenarios is a
	// subset of them unless the tier is full.
	Available int32 `json:"available"`

	// ResolvedAt is when the operator resolved the tier.
	ResolvedAt metav1.Time `json:"resolvedAt"`
}

// MaxPathCoverageRows caps each list of status.pathCoverage.
const MaxPathCoverageRows = 30

// PathCoverage counts a run's model calls along the paths a call can take. The
// counts come from the placement records the scheduler wrote into the run's
// answers, so they are what the run did, not what the suite was meant to do.
type PathCoverage struct {
	// Calls is the number of placed model calls read from the run's transcripts.
	// Zero means the transcripts held none (a run from before the records were
	// kept), and every row below is then empty.
	Calls int32 `json:"calls"`

	// Transcripts is the number of iterations whose transcript held at least one
	// placed call, out of status.iterationsCompleted.
	Transcripts int32 `json:"transcripts"`

	// Kinds counts calls by the path that sent them: triage, tool-turn, simple.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=30
	Kinds []PathCount `json:"kinds,omitempty"`

	// Phases counts calls by where in the thread they happened: advisory,
	// selection, reading, triage, evaluation, synthesis.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=30
	Phases []PathCount `json:"phases,omitempty"`

	// Models counts calls by the model they ran on.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=30
	Models []PathCount `json:"models,omitempty"`

	// Providers counts calls by the engine type of the model server they ran
	// on (ollama, vllm, openai-compatible).
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=30
	Providers []PathCount `json:"providers,omitempty"`

	// Thinking counts calls by the thinking setting of the agent that made
	// them: on or off when the Agent sets spec.think, default when it leaves
	// the model's own default, unknown when the agent was not found.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=30
	Thinking []PathCount `json:"thinking,omitempty"`

	// Gaps lists the paths the crew has that the run never took: a call kind or
	// phase with no call, a provider among the crew's model servers with no
	// call, a thinking setting some agent declares with no call. Empty means
	// every path the crew declares was exercised.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=30
	Gaps []string `json:"gaps,omitempty"`
}

// PathCount is one row of a path-coverage table.
type PathCount struct {
	// Name is the kind, phase, model, provider or thinking setting.
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// Calls is how many calls took this path.
	Calls int32 `json:"calls"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=cfs
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Crew",type=string,JSONPath=`.spec.crewRef`
// +kubebuilder:printcolumn:name="Tier",type=string,JSONPath=`.spec.tier`
// +kubebuilder:printcolumn:name="Progress",type=string,JSONPath=`.status.iterationsCompleted`
// +kubebuilder:printcolumn:name="Total",type=integer,JSONPath=`.status.iterationsTotal`
// +kubebuilder:printcolumn:name="Passed",type=integer,JSONPath=`.status.passed`
// +kubebuilder:printcolumn:name="Failed",type=integer,JSONPath=`.status.failed`
// +kubebuilder:printcolumn:name="PassAllK",type=integer,JSONPath=`.status.consistency.meanPassAllK`
// +kubebuilder:printcolumn:name="Judge",type=string,JSONPath=`.status.judge.phase`
// +kubebuilder:printcolumn:name="Quality",type=integer,JSONPath=`.status.judge.mean`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// CrewFitnessSuite drives an N-iteration sweep of a fitness script set
// against a crew, aggregates per-iteration results, and persists an
// XLSX artifact to the NATS Object Store. The artifact is downloaded
// from the kubemoot dashboard.
type CrewFitnessSuite struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CrewFitnessSuiteSpec   `json:"spec,omitempty"`
	Status CrewFitnessSuiteStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// CrewFitnessSuiteList contains a list of CrewFitnessSuite.
type CrewFitnessSuiteList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CrewFitnessSuite `json:"items"`
}

func init() {
	registerTypes(&CrewFitnessSuite{}, &CrewFitnessSuiteList{})
}
