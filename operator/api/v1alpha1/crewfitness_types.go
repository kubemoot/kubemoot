/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CrewFitnessSpec defines the desired state of CrewFitness
type CrewFitnessSpec struct {
	// CrewRef references the Crew CR in the same namespace
	// +kubebuilder:validation:Required
	CrewRef string `json:"crewRef"`

	// TestRef is the key in the ConfigMap (without .adl extension)
	// +kubebuilder:validation:Required
	TestRef string `json:"testRef"`

	// ConfigMapRef is the name of an existing ConfigMap containing ADL test definitions.
	// When empty, the operator creates a ConfigMap from TestContent.
	// +optional
	ConfigMapRef string `json:"configMapRef,omitempty"`

	// TestContent is the raw ADL test content. When set, the operator creates
	// a ConfigMap owned by this CR. Mutually exclusive with ConfigMapRef.
	// +optional
	TestContent string `json:"testContent,omitempty"`

	// TTL is the duration after completion before auto-deletion (e.g., "24h", "1h30m")
	// When unset, the CrewFitness CR is not auto-deleted.
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`

	// SandboxReadRole names the ClusterRole the operator binds, in the sandbox namespace of a trial
	// whose scenario declares a SETUP, to the ServiceAccounts of the crew's agents and MCP servers, so
	// the crew can read the situation it is asked about. Empty means the built-in "view". The role
	// must be one the operator may bind (the chart's fitness.sandboxReadRoles lists others). A
	// crew that already reads cluster-wide needs it for nothing.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	SandboxReadRole string `json:"sandboxReadRole,omitempty"`

	// TimeScale multiplies every time gate of the scenario: its MAX_DURATION and each
	// "within N seconds" assertion. The scenario keeps its reference limits; the
	// scale lets the same scenario test fairly on a slow single accelerator (a
	// scale above 1) and on a large cluster (a scale below 1). A decimal string
	// such as "2.5", or "auto" for the scale the operator derives from the measured
	// generation speeds (KubemootConfig status.autoTimeScale); zero, negative and
	// other non-numeric values are rejected. Empty
	// means the cluster default (spec.fitness.timeScale of the KubemootConfig),
	// and "1" when that is unset. A run created by a suite gets the suite's scale.
	// +optional
	// +kubebuilder:validation:MaxLength=16
	// +kubebuilder:validation:Pattern=`^(auto|0*[1-9][0-9]*(\.[0-9]+)?|0+\.[0-9]{0,2}[1-9][0-9]*)$`
	TimeScale string `json:"timeScale,omitempty"`
}

// AssertionResult captures the outcome of a single ADL assertion
type AssertionResult struct {
	// Raw is the original ASSERT(...) text
	Raw string `json:"raw"`

	// Passed indicates whether the assertion succeeded
	Passed bool `json:"passed"`

	// Message explains the result
	Message string `json:"message"`
}

// CrewFitnessPhase represents the lifecycle phase of a fitness test
type CrewFitnessPhase string

const (
	CrewFitnessPhasePending CrewFitnessPhase = "Pending"
	CrewFitnessPhaseRunning CrewFitnessPhase = "Running"
	CrewFitnessPhasePassed  CrewFitnessPhase = "Passed"
	CrewFitnessPhaseFailed  CrewFitnessPhase = "Failed"
	CrewFitnessPhaseError   CrewFitnessPhase = "Error"
)

// CrewFitnessQuality is what a run did for the model quality evidence kept in the
// kubemoot_model_quality bucket.
type CrewFitnessQuality struct {
	// Work is the kind of work the scenario declares it tests (tests: gather,
	// calculate, fact-check, answer or triage).
	// +kubebuilder:validation:MaxLength=32
	Work string `json:"work"`

	// Builds are the model builds that did that work in the run.
	// +optional
	// +kubebuilder:validation:MaxItems=16
	Builds []string `json:"builds,omitempty"`

	// Right is whether the scenario's own assertions all passed: the rule of
	// rightness for the work.
	Right bool `json:"right"`

	// Recorded is true when a result was written for every build. A run whose work
	// had no known model build writes nothing, and Note says so.
	Recorded bool `json:"recorded"`

	// Note says why nothing was written, or what was left out.
	// +optional
	// +kubebuilder:validation:MaxLength=512
	Note string `json:"note,omitempty"`
}

// CrewFitnessSetupPhase is where a trial's scenario setup stands.
// +kubebuilder:validation:Enum=Running;Ready;Failed
type CrewFitnessSetupPhase string

const (
	// CrewFitnessSetupRunning: the operator is applying the setup's steps and waiting for their conditions.
	CrewFitnessSetupRunning CrewFitnessSetupPhase = "Running"
	// CrewFitnessSetupReady: every operation of the setup is done and the question is asked.
	CrewFitnessSetupReady CrewFitnessSetupPhase = "Ready"
	// CrewFitnessSetupFailed: an operation failed or its condition never came; the trial is in phase Error.
	CrewFitnessSetupFailed CrewFitnessSetupPhase = "Failed"
)

// CrewFitnessSetup is the progress of the scenario's SETUP: the fixtures a trial is judged against,
// applied to a sandbox namespace the operator creates for this trial and deletes when it ends.
type CrewFitnessSetup struct {
	// Phase is Running while the setup is applied, Ready when the question may be asked, Failed when
	// the trial could not get the situation its scenario describes.
	Phase CrewFitnessSetupPhase `json:"phase"`

	// Sandbox is the namespace the fixtures live in, labelled with this trial.
	Sandbox string `json:"sandbox"`

	// Operations is how many operations (an apply or a wait) the setup has.
	Operations int32 `json:"operations"`

	// Done is how many operations are finished; the next one is operation number Done+1.
	Done int32 `json:"done"`

	// Step is the step the setup is in, by the scenario's name for it.
	// +optional
	Step string `json:"step,omitempty"`

	// WaitingSince is when the operation now waited on was first looked at. A wait that has not seen
	// its condition a safety timeout after this fails the trial; the wait itself ends on the state.
	// +optional
	WaitingSince *metav1.Time `json:"waitingSince,omitempty"`

	// Message says what the setup is waiting for, or why it failed.
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	Message string `json:"message,omitempty"`
}

// CrewFitnessStatus defines the observed state of CrewFitness
type CrewFitnessStatus struct {
	// Phase is the current lifecycle phase
	Phase CrewFitnessPhase `json:"phase,omitempty"`

	// StartedAt records when the fitness test Job was created
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`

	// CompletedAt records when the fitness test Job finished
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`

	// DurationMs is the wall-clock duration of the test in milliseconds
	DurationMs int64 `json:"durationMs,omitempty"`

	// JobRef is the name of the Kubernetes Job running the test
	// +optional
	JobRef string `json:"jobRef,omitempty"`

	// Assertions contains per-assertion pass/fail results
	// +optional
	Assertions []AssertionResult `json:"assertions,omitempty"`

	// Error provides details when Phase is Error
	// +optional
	Error string `json:"error,omitempty"`

	// Quality says what the run did for the model quality evidence: present only
	// when the scenario declares the kind of work it tests.
	// +optional
	Quality *CrewFitnessQuality `json:"quality,omitempty"`

	// Setup is the progress of the scenario's SETUP; present only when the scenario declares one.
	// +optional
	Setup *CrewFitnessSetup `json:"setup,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=cf
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Crew",type=string,JSONPath=`.spec.crewRef`
// +kubebuilder:printcolumn:name="Test",type=string,JSONPath=`.spec.testRef`
// +kubebuilder:printcolumn:name="Duration",type=integer,JSONPath=`.status.durationMs`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// CrewFitness is the Schema for the crewfitnesses API.
// A CrewFitness runs a single ADL fitness test against a deployed Crew's
// discussion endpoint. The operator creates a Job that POSTs a question,
// streams SSE signals, evaluates assertions, and reports results in status.
type CrewFitness struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CrewFitnessSpec   `json:"spec,omitempty"`
	Status CrewFitnessStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// CrewFitnessList contains a list of CrewFitness
type CrewFitnessList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CrewFitness `json:"items"`
}

func init() {
	registerTypes(&CrewFitness{}, &CrewFitnessList{})
}
