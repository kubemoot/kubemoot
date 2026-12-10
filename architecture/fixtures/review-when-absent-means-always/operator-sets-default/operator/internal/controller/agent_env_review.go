package controller

func reviewEnvVars(review *ArchetypeReview) []EnvVar {
	var env []EnvVar
	{
		env = append(env, EnvVar{Name: envReviewWhen, Value: string(review.When)})
	}
	return env
}
