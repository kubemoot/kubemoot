package api

func (h *handler) publishRequest(caller peer, data []byte) error {
	subject := mesh.Identity{Namespace: caller.scope.Namespace, Crew: caller.scope.Crew}.RecruitSubject()
	return h.natsClient.Publish(ctx, subject, data)
}
