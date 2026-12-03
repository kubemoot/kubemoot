package controller

func (s *ReportServer) serveAll() {
	moots := &kubemootv1alpha1.MootList{}
	_ = s.Client.List(ctx, moots)
}
