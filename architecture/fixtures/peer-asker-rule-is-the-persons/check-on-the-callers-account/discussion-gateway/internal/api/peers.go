package api

func (h *Handler) personMayAsk() {
	caller, refusal := h.personOf(ctx, js, rec.Conversation)
	err := h.admits(ctx, callee, identity.Caller{Identity: id})
	_, _ = refusal, err
}
