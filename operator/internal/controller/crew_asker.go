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

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

// recordEvaluatorReachable puts what the last question to the policy's crew found on the policy's
// status, once per change. An unchanged condition writes nothing, so a policy asked a thousand
// times is written once.
func recordEvaluatorReachable(ctx context.Context, c client.Client, policy *kubemootv1alpha1.MCPQualityPolicy, askErr error) {
	condition := metav1.Condition{
		Type:               conditionTypeEvaluatorReachable,
		Status:             metav1.ConditionTrue,
		Reason:             crewask.ReasonOf(askErr),
		Message:            "the crew answered",
		ObservedGeneration: policy.Generation,
	}
	if askErr != nil {
		condition.Status, condition.Message = metav1.ConditionFalse, askErr.Error()
	}
	base := policy.DeepCopy()
	if !meta.SetStatusCondition(&policy.Status.Conditions, condition) {
		return
	}
	if err := c.Status().Patch(ctx, policy, client.MergeFrom(base)); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to record the evaluator's reachability", "policy", policy.Name)
	}
}
