/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/crewask"
)

// conditionTypeEvaluatorReachable is the MCPQualityPolicy condition that says whether the crew
// the policy asks answers: True with Answered, False with Refused, Unreachable or NoAnswer.
const conditionTypeEvaluatorReachable = "EvaluatorReachable"

// defaultCrewAsker is the one door client the operator asks crews with: the Moot's door of the
// crew's namespace, under the operator's own ServiceAccount token.
var defaultCrewAsker = sync.OnceValue(func() crewask.Asker {
	return &crewask.DoorClient{
		DoorURL: func(namespace string) string {
			return door{namespace: namespace, name: mootDoorGatewayName}.address()
		},
		Token: crewask.FileToken(crewask.DefaultTokenFile),
	}
})

// askedCrew is the crew a reference names, in the namespace of the object that holds it.
func askedCrew(ref *kubemootv1alpha1.AskedCrewRef, ownerNamespace string) (crewask.Ref, error) {
	if ref == nil || ref.Name == "" {
		return crewask.Ref{}, fmt.Errorf("%w: no crewRef names the crew to ask", crewask.ErrUnreachable)
	}
	return crewask.Ref{Namespace: ref.ResolvedNamespace(ownerNamespace), Name: ref.Name}, nil
}

// askCrew asks the crew a reference names through asker, or through the door client when asker is nil.
func askCrew(ctx context.Context, asker crewask.Asker, ref *kubemootv1alpha1.AskedCrewRef, ownerNamespace, question string) (string, error) {
	crew, err := askedCrew(ref, ownerNamespace)
	if err != nil {
		return "", err
	}
	if asker == nil {
		asker = defaultCrewAsker()
	}
	return asker.Ask(ctx, crew, question)
}

// defaultQualitySafetyNet is the safety net of a question to a policy's crew when the policy sets
// none: the 300 seconds the CRD default, the chart and the docs name.
const defaultQualitySafetyNet = 300 * time.Second

// qualityAgentTimeout is the policy's safety net for one question to its crew, 300s when unset.
func qualityAgentTimeout(considering *kubemootv1alpha1.ConsideringConfig) time.Duration {
	if considering.TimeoutSeconds > 0 {
		return time.Duration(considering.TimeoutSeconds) * time.Second
	}
	return defaultQualitySafetyNet
}

// askQualityCrew asks the policy's crew one question under a child context that carries the
// policy's safety net, and hands the outcome to record on the parent context. The outcome of a
// question the safety net ended is therefore recorded on a live context, never on the expired one.
// record may be nil for a caller that leaves the policy's condition to its one writer.
func askQualityCrew(
	ctx context.Context,
	asker crewask.Asker,
	policy *kubemootv1alpha1.MCPQualityPolicy,
	question string,
	record func(ctx context.Context, askErr error),
) (string, error) {
	askCtx, cancel := context.WithTimeout(ctx, qualityAgentTimeout(policy.Spec.Considering))
	defer cancel()
	reply, err := askCrew(askCtx, asker, policy.Spec.Considering.CrewRef, policy.Namespace, question)
	if record != nil {
		record(ctx, err)
	}
	return reply, err
}

// reachableMessages are the stable messages of the EvaluatorReachable condition: one per reason, so
// a changing detail never rewrites the condition. The detail goes to the log and an Event.
var reachableMessages = map[string]string{
	crewask.ReasonAnswered:        "the crew answered",
	crewask.ReasonRefused:         "the crew's door refused the operator",
	crewask.ReasonUnreachable:     "the crew's door could not be reached",
	crewask.ReasonNoAnswer:        "the crew gave no answer",
	crewask.ReasonTokenUnreadable: "the operator's ServiceAccount token could not be read",
}

// recordEvaluatorReachable puts what the last question to the policy's crew found on the policy's
// status, once per change. An unchanged condition writes nothing, so a policy asked a thousand
// times is written once. The catalog controller is the one writer of this condition.
func recordEvaluatorReachable(ctx context.Context, c client.Client, recorder events.EventRecorder, policy *kubemootv1alpha1.MCPQualityPolicy, askErr error) {
	reason := crewask.ReasonOf(askErr)
	condition := metav1.Condition{
		Type:               conditionTypeEvaluatorReachable,
		Status:             metav1.ConditionTrue,
		Reason:             reason,
		Message:            reachableMessages[reason],
		ObservedGeneration: policy.Generation,
	}
	if askErr != nil {
		condition.Status = metav1.ConditionFalse
		logf.FromContext(ctx).Info("The quality policy's crew did not answer", "policy", policy.Name, "reason", reason, "detail", askErr.Error())
	}
	base := policy.DeepCopy()
	if !meta.SetStatusCondition(&policy.Status.Conditions, condition) {
		return
	}
	if err := c.Status().Patch(ctx, policy, client.MergeFrom(base)); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to record the evaluator's reachability", "policy", policy.Name)
		return
	}
	if askErr != nil && recorder != nil {
		recorder.Eventf(policy, nil, corev1.EventTypeWarning, reason, "AskCrew", "%s", askErr.Error())
	}
}
