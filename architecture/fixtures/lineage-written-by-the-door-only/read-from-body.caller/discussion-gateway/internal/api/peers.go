package api

func (h *Handler) decide() {
	callee := req.Callee
	thread := req.CallerCrew
	_, _ = callee, thread
}
