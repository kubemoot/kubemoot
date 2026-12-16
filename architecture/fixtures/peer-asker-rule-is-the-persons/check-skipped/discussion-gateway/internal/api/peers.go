package api

func (h *Handler) personMayAsk() {
	caller, refusal := h.personOf(ctx, js, rec.Conversation)
	err := error(nil)
	_, _ = refusal, err
}
