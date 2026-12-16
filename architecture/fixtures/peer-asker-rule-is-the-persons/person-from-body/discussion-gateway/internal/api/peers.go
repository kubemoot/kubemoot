package api

func (h *Handler) personMayAsk() {
	caller, refusal := h.personOf(ctx, js, rec.Conversation)
	err := h.admits(ctx, callee, caller)
	_, _ = refusal, err
	owner := req.Principal
	_ = owner
}
