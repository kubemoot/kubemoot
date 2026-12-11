package controller

const envModelCandidatesMulling = "KUBEMOOT_MODEL_CANDIDATES_MULLING"

func candidateEnvVars(mulling, triage *modelPick) []corev1.EnvVar {
	return []corev1.EnvVar{{Name: envModelCandidatesMulling, Value: "[]"}}
}
