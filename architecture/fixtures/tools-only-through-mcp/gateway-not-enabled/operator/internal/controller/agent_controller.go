package controller

func env() []EnvVar {
	return []EnvVar{
		{Name: "KUBEMOOT_GATEWAY_ENABLED", Value: valueFalse},
	}
}
