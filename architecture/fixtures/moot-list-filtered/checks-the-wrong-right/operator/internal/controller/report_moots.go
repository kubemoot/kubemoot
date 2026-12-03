package controller

func (s *ReportServer) visibleMoots(ctx context.Context, id *identity.Identity) ([]Moot, error) {
	visible := []Moot{}
	for _, moot := range all {
		if ok, _ := s.mayViewNamespace(ctx, id, moot.Status.Namespace); ok {
			visible = append(visible, moot)
		}
	}
	return visible, nil
}

// VIOLATION: a person who may list namespaces is not a person who may read their crews.
func (s *ReportServer) mayViewNamespace(ctx context.Context, id *identity.Identity, namespace string) (bool, error) {
	return s.Auth.Allowed(ctx, id, authorizationv1.ResourceAttributes{Verb: "list", Resource: "namespaces"})
}

func (s *ReportServer) serveMoots(w http.ResponseWriter, r *http.Request) {
	items, _ := s.visibleMoots(r.Context(), nil)
	_ = items
}

