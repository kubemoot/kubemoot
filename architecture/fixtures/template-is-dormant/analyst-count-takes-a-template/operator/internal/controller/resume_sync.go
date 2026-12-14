package controller

// compileCrewResumes lists the crew's tooler agents and builds one resume
// each (the coordinator itself is excluded — it is the selector, not a
// candidate). Sorted by name so the hash is deterministic. A failed list is an error, never an empty
// crew: the empty record tells the coordinator it is alone.
func (r *AgentReconciler) compileCrewResumes(ctx context.Context, coordinator *kubemootv1alpha1.Agent, crewName string) ([]AgentResume, error) {
	agentList := &kubemootv1alpha1.AgentList{}
	listOpts := []client.ListOption{client.InNamespace(coordinator.Namespace)}
	if crewName != "" && crewName != coordinator.Namespace {
		listOpts = append(listOpts, client.MatchingLabels{labelCrew: crewName})
	}
	if err := r.List(ctx, agentList, listOpts...); err != nil {
		return nil, err
	}

	var resumes []AgentResume
	for i := range agentList.Items {
		a := &agentList.Items[i]
		if a.Name == coordinator.Name || isCoordinator(a) || isTemplate(a) {
			continue
		}
		resumes = append(resumes, buildAgentResume(a))
	}
	sort.Slice(resumes, func(i, j int) bool { return resumes[i].Name < resumes[j].Name })
	return resumes, nil
}
