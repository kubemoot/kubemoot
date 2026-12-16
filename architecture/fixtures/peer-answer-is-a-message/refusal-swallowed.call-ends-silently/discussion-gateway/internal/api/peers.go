package api

func (h *Handler) answerPeerRefusal() {
	world.answerCaller(ctx, rec, outcome, reason)
}
