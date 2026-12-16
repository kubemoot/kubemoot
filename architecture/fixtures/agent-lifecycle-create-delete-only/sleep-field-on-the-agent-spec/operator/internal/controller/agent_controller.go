package controller

func replicasOf(n int32) int32 {
	replicas := int32(1)
	if n > 0 {
		replicas = n
	}
	return replicas
}
