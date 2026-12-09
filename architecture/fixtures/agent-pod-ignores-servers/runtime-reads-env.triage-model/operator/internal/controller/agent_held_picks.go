package controller

const (
	envModelModel    = "KUBEMOOT_MODEL_MODEL"
	envModelEndpoint = "KUBEMOOT_MODEL_ENDPOINT"
	envModelServer   = "KUBEMOOT_MODEL_SERVER"
	envTriageModel   = "KUBEMOOT_TRIAGE_MODEL_MODEL_ID"
)

func modelBindingEnvVars(mulling, triage *modelPick) []corev1.EnvVar {
	return []corev1.EnvVar{{Name: envModelModel, Value: mulling.ModelID}}
}

func seedPicks(existing *appsv1.Deployment, created bool, mulling, triage *modelPick) (*modelPick, *modelPick) {
	if created {
		return mulling, triage
	}
	return heldFrom(existing)
}

func modelSeedEnvVars(mulling, triage *modelPick) []corev1.EnvVar {
	return append(modelBindingEnvVars(mulling, triage), candidateEnvVars(mulling, triage)...)
}

func modelBindingValues(mulling, triage *modelPick) map[string]string {
	return map[string]string{envModelModel: mulling.ModelID}
}
