package api

func (h *Handler) personMayAsk() {
	caller, refusal := h.askerOf(rec), error(nil)
	err := h.admits(ctx, callee, caller)
	_, _ = refusal, err
}
