package api

func (h *Handler) decide() {
	if !policy.Allows(caller.scope.Crew, req.Callee) {
		return
	}
}
