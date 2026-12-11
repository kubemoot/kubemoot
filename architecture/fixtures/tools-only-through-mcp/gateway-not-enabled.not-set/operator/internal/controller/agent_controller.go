package controller

func env() []EnvVar {
	return []EnvVar{
		{Name: "KUBEMOOT_NAMESPACE", Value: valueTrue},
	}
}
