package controller

func (r *AgentReconciler) syncCrewResumes(ctx context.Context, coordinator *kubemootv1alpha1.Agent) {
	log := logf.FromContext(ctx)
	if !isCoordinator(coordinator) {
		return
	}
	scope, err := coordinatorScope(coordinator)
	if err != nil {
		log.Info("Crew resumes not synced: the crew cannot be scoped", "error", err.Error())
		return
	}
	crewName := scope.Crew

	// The resume index is read by an indexer Job that dials the crew's bus account with a credential the
	// operator mints for the crew's resumes bucket, and it mints that only for a crew that has a Crew
	// resource. A crew without one (a draft that holds no discussions) has no credential, and an indexer
	// Job for it would wait for a Secret that is never made; it gets no resume index, and one that an
	// earlier release made is removed, with its Job.
	if !r.crewExists(ctx, coordinator.Namespace, crewName) {
		log.V(1).Info("No Crew resource for the coordinator's crew: no resume index", "crew", crewName)
		r.retireResumeRAGSource(ctx, coordinator, crewName)
		return
	}

	resumes, err := r.compileCrewResumes(ctx, coordinator, crewName)
	if err != nil {
		log.Info("Crew resumes not synced: the crew's agents could not be listed", "crew", crewName, "error", err.Error())
		return
	}
	if len(resumes) == 0 {
		r.publishEmptyCrew(ctx, coordinator, scope)
		return
	}
	skills := r.listCrewSkills(ctx, coordinator, crewName)
	newHash := CombinedResumeHash(resumes, skills)

	embeddingModelRef, ok := r.resumeEmbeddingModel(ctx, coordinator, crewName)
	if !ok {
		return
	}
	ragSourceName := resumeRAGSourceName(crewName)
	if r.resumesUnchanged(ctx, coordinator.Namespace, ragSourceName, newHash, embeddingModelRef, scope) {
		log.V(1).Info("Crew resumes unchanged, skipping re-embed", "crew", crewName)
		return
	}

	if !r.writeResumesToNATS(ctx, scope, resumes, skills) {
		return
	}
	desiredSpec := buildResumeRAGSourceSpec(scope, newHash, embeddingModelRef)
	if r.createOrUpdateResumeRAGSource(ctx, coordinator, ragSourceName, crewName, desiredSpec) {
		log.Info("Resume RAGSource synced", "crew", crewName, "agents", len(resumes), "hash", newHash[:12])
	}
}

func (r *AgentReconciler) publishEmptyCrew(ctx context.Context, coordinator *kubemootv1alpha1.Agent, scope crewscope.Scope) {
	log := logf.FromContext(ctx)
	if r.NATS.Configured() {
		skills := r.listCrewSkills(ctx, coordinator, scope.Crew)
		wrote, err := putEmptyCrewRecord(r.NATS.In(scope.Namespace), scope, skills)
		if err != nil {
			log.Error(err, "Failed to write the empty crew record to NATS KV", "namespace", scope.Namespace, "crew", scope.Crew)
			return
		}
		if wrote {
			log.Info("Wrote the empty crew record to NATS KV: the coordinator answers alone", "namespace", scope.Namespace, "crew", scope.Crew, "skills", len(skills))
		}
	}
	r.retireResumeRAGSource(ctx, coordinator, scope.Crew)
}

func putEmptyCrewRecord(kv resumeKVStore, scope crewscope.Scope, skills []SkillResume) (bool, error) {
	record, err := marshalResumePayload([]AgentResume{}, skills)
	if err != nil {
		return false, err
	}
	current, err := kv.GetKVValue(resumeBucket(scope.Crew), scope.ResumeKey())
	if err == nil && bytes.Equal(current, record) {
		return false, nil
	}
	return true, kv.PutKVValue(resumeBucket(scope.Crew), scope.ResumeKey(), record)
}

func (r *AgentReconciler) compileCrewResumes(ctx context.Context, coordinator *kubemootv1alpha1.Agent, crewName string) ([]AgentResume, error) {
	agentList := &kubemootv1alpha1.AgentList{}
	listOpts := []client.ListOption{client.InNamespace(coordinator.Namespace)}
	if crewName != "" && crewName != coordinator.Namespace {
		listOpts = append(listOpts, client.MatchingLabels{labelCrew: crewName})
	}
	if err := r.List(ctx, agentList, listOpts...); err != nil {
		return nil, nil
	}

	var resumes []AgentResume
	for i := range agentList.Items {
		a := &agentList.Items[i]
		if a.Name == coordinator.Name || isCoordinator(a) {
			continue
		}
		resumes = append(resumes, buildAgentResume(a))
	}
	sort.Slice(resumes, func(i, j int) bool { return resumes[i].Name < resumes[j].Name })
	return resumes, nil
}
