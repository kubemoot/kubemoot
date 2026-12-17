package controller

var formationChecks = []formationCheck{
	checkFormationEnabled,
	checkMootLive,
	checkDefinitionExists,
	checkDefinitionBaseline,
	checkTemplateInPool,
	checkCrewCount,
	checkAgentCount,
	checkDepth,
	checkQuotaHeadroom,
}

// AdmitFormation answers whether the Moot may form a crew now: the formation is on, the crew definition
// has a fitness baseline, the template is in the pool, the limits hold and the namespace's quota has the pods.
// It reads the cluster and creates nothing: the assembler calls it, and what it forms is its own work.
func AdmitFormation(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, req FormationRequest) Decision {
	return runAdmission(ctx, c, moot, req, formationChecks)
}

// runAdmission is the one walk over a list of checks: in order, the first refusal answers, and the approval is
// decided last.
func runAdmission(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, req FormationRequest, checks []formationCheck) Decision {
	v := &poolView{moot: moot, policy: moot.EffectiveCrews(), req: req, reader: c}
	for _, check := range checks {
		if refusal := check(ctx, v); refusal != nil {
			refusal.Approval = v.policy.Approval
			return *refusal
		}
	}
	return approvalDecision(v.policy.Approval)
}

func checkFormationEnabled(_ context.Context, v *poolView) *Decision {
	if v.policy.FormationEnabled {
		return nil
	}
	return refuse(ReasonFormationOff, "Moot %s does not form crews on its own: spec.crews.formation.enabled is not true", v.moot.Name)
}

// checkDefinitionBaseline refuses a definition with no recorded fitness baseline: assembly waits until fitness
// can measure what is formed.
func checkDefinitionBaseline(ctx context.Context, v *poolView) *Decision {
	ok, err := hasFitnessBaseline(ctx, v.reader, v.moot.Status.Namespace, v.req.Definition)
	if err != nil {
		return refuse(ReasonNoBaseline, "the fitness record of crew definition %s could not be read: %v", v.req.Definition, err)
	}
	if ok {
		return nil
	}
	return refuse(ReasonNoBaseline, "crew definition %s has no fitness baseline: no CrewFitnessSuite of it has completed", v.req.Definition)
}

// hasFitnessBaseline reports whether the crew definition has a recorded fitness baseline: a CrewFitnessSuite
// of the crew that has run to completion with at least one iteration, its judge pass (when it has one) done.
// A suite that is still running, failed or cancelled records no baseline.
func hasFitnessBaseline(ctx context.Context, c client.Reader, namespace, crew string) (bool, error) {
	suites := &kubemootv1alpha1.CrewFitnessSuiteList{}
	if err := c.List(ctx, suites, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for i := range suites.Items {
		if suites.Items[i].Spec.CrewRef == crew && suiteRecordsBaseline(&suites.Items[i]) {
			return true, nil
		}
	}
	return false, nil
}

func suiteRecordsBaseline(s *kubemootv1alpha1.CrewFitnessSuite) bool {
	st := &s.Status
	if st.Phase != kubemootv1alpha1.CrewFitnessSuitePhaseCompleted || st.IterationsCompleted < 1 {
		return false
	}
	return st.Judge == nil || st.Judge.Phase == kubemootv1alpha1.FitnessJudgePhaseComplete
}
