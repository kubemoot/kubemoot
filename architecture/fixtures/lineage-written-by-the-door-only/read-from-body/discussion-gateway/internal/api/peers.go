package api

func (h *Handler) decide() {
	callee := req.Callee
	thread := req.ThreadID
	chain := req.Chain
	_, _ = callee, thread
}
