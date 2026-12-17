package controller

func claimsSourcedEnv(crew *Crew) []EnvVar {
	if crew == nil || crew.Spec.Claims == nil || !crew.Spec.Claims.Sourced {
		return nil
	}
	return []EnvVar{{Name: "KUBEMOOT_CLAIMS_SOURCED", Value: "true"}}
}
