package api

func (h *Handler) decide() {
	callee := req.Callee
	thread := req.ThreadID
	_, _ = callee, thread
}
