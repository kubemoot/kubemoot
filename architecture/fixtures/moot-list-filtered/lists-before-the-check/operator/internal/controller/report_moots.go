package controller

func (s *ReportServer) visibleMoots(ctx context.Context, id *identity.Identity) ([]Moot, error) {
	visible := []Moot{}
	for _, moot := range all {
		visible = append(visible, moot) // VIOLATION: before the check
		if ok, _ := s.mayViewNamespace(ctx, id, moot.Status.Namespace); !ok {
			continue
		}
	}
	return visible, nil
}

func (s *ReportServer) mayViewNamespace(ctx context.Context, id *identity.Identity, namespace string) (bool, error) {
	return s.Auth.Allowed(ctx, id, authorizationv1.ResourceAttributes{
		Namespace: namespace, Verb: verbGet, Group: "kubemoot.ai", Resource: crewsResource,
	})
}

func (s *ReportServer) serveMoots(w http.ResponseWriter, r *http.Request) {
	items, _ := s.visibleMoots(r.Context(), nil)
	_ = items
}

