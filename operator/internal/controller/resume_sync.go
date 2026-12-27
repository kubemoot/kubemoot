/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// resume_sync.go restores the embedding-based resume pipeline that drives
// coordinator subcommittee (triage) selection. It was shipped 2026-03-23 and
// demolished as collateral in 47e09c0 (the v2 agent-scheduling clean slate);
// the agent-runtime side (ResumeSearchClient, vector pre-filter BEFORE
// broadcast) survived intact and only waits on the operator to (a) publish each
// crew's agent resumes and (b) point the coordinator at the resume query
// service. See tasks/notes/Restore Resume-Based Subcommittee Selection.md.
//
// Flow (deploy-time, hash-gated — NOT per-discussion):
//
//	coordinator Agent reconcile
//	  → compile a resume per crew tooler (from the Agent specs)
//	  → write the resume set to NATS KV bucket kubemoot_crew_resumes, key=<ns>.<crew>
//	      (and delete the unscoped key <crew> it replaces)
//	  → create/update a per-crew RAGSource crew-<crew>-resumes in the crew namespace
//	      copying the cluster's existing embeddingModel; the RAGSource controller
//	      provisions the namespace's vector store schema, runs the indexer
//	      (embeds) and stands up the query service automatically
//	  → buildEnvVars injects KUBEMOOT_RESUME_SEARCH_ENDPOINT on the coordinator
//
// Change detection anchors on the RAGSource's NatsKV.ContentHash: re-embedding
// happens only when an agent's resume changes, so resumes are ready before the
// first discussion and never perturb run timing. Per-crew collections keep
// crews isolated (each RAGSource has its own collection in the namespace's
// schema); the RAGSource is owner-referenced to the coordinator so it is
// garbage-collected with the crew.
package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	triageSummaryAnno = "kubemoot.ai/triage-summary"
	resumeQueryPort   = 8000
	roleCoordinator   = "coordinator"
	roleToolerResume  = "tooler"
)

// syncCrewResumes compiles the crew's agent resumes and publishes them for
// embedding-based triage. Only acts on the coordinator agent (it owns the crew
// view). Non-fatal: every failure logs and returns so a resume hiccup never
// blocks the coordinator from coming up — the agent-runtime degrades to keyword
// self-selection when the resume search is unavailable.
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

// publishEmptyCrew tells the coordinator its crew has no other agent. It writes the crew's resume record
// with no agent entry: an empty JSON array, or only the crew's skills when it has some (the runtime reads
// a record that names no agent as "the coordinator is alone", and its skill catalog stays). An absent
// record means nothing is published yet, which the runtime never reads as empty. It also removes the
// crew's resume RAGSource: an index of agents that are gone has nothing to rank, and a later agent must
// rebuild it (the unchanged-hash check would otherwise see the old hash and skip the publish).
// Non-fatal, like the rest of the resume sync.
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

// resumeKVStore reads and writes one key of a NATS KV bucket.
type resumeKVStore interface {
	resumeKVReader
	PutKVValue(bucket, key string, value []byte) error
}

// putEmptyCrewRecord writes the crew's record with no agent entry (see publishEmptyCrew) under its scoped
// resume key. It writes only when the stored record differs, so a reconcile that changes nothing does not
// bump the revision every coordinator reloads on; it reports whether it wrote.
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

// crewExists reports whether the namespace has a live Crew of that name, the condition under which the
// bus controller mints the credential the crew's resume indexer needs (see ensureServiceCreds).
func (r *AgentReconciler) crewExists(ctx context.Context, namespace, crewName string) bool {
	var crews kubemootv1alpha1.CrewList
	if err := r.List(ctx, &crews, client.InNamespace(namespace)); err != nil {
		return true // an unreadable list says nothing: leave the index as it is
	}
	for i := range crews.Items {
		if crews.Items[i].Name == crewName && crews.Items[i].DeletionTimestamp.IsZero() {
			return true
		}
	}
	return false
}

// retireResumeRAGSource deletes the crew's resume RAGSource, and with it (by owner reference) its
// indexer Job and pod, when the operator made it. A RAGSource of that name that a person made is left.
func (r *AgentReconciler) retireResumeRAGSource(ctx context.Context, coordinator *kubemootv1alpha1.Agent, crewName string) {
	rs := &kubemootv1alpha1.RAGSource{}
	if err := r.Get(ctx, types.NamespacedName{Name: resumeRAGSourceName(crewName), Namespace: coordinator.Namespace}, rs); err != nil {
		return
	}
	deleteGeneratedRAGSource(ctx, r.Client, coordinator, rs)
}

// coordinatorScope is the coordinator's namespace and crew: the crew label, or
// the namespace when the label is absent.
func coordinatorScope(coordinator *kubemootv1alpha1.Agent) (crewscope.Scope, error) {
	crewName := coordinator.Labels[labelCrew]
	if crewName == "" {
		crewName = coordinator.Namespace
	}
	return crewscope.New(coordinator.Namespace, crewName)
}

// resumeRAGSourceName names the crew's resume RAGSource, a namespaced object
// in the crew namespace (its query service is <name>-query).
func resumeRAGSourceName(crewName string) string {
	return fmt.Sprintf("crew-%s-resumes", crewName)
}

// resumeSearchEndpoint is the URL of the crew's resume query service, which the
// coordinator is given as KUBEMOOT_RESUME_SEARCH_ENDPOINT and its egress allows. crew
// is the crew label; an empty one means the agent's namespace is the crew.
func resumeSearchEndpoint(engine kubemootv1alpha1.QueryServiceEngine, agent *kubemootv1alpha1.Agent, crew string) string {
	return ragQueryEndpoint(engine, resumeRAGSourceName(stringOrDefault(crew, agent.Namespace)), agent.Namespace, resumeQueryPort)
}

// resumesUnchanged reports whether the resume RAGSource already carries hash and
// reads the crew's scoped key, and the record itself is in the bucket. A
// RAGSource with the same content under an old key still needs its spec
// rewritten; a spec whose record is gone (a recreated bucket, a renamed
// namespace) needs the record republished, which the spec hash alone cannot show.
func (r *AgentReconciler) resumesUnchanged(ctx context.Context, namespace, ragSourceName, hash, embeddingModelRef string, scope crewscope.Scope) bool {
	existing := &kubemootv1alpha1.RAGSource{}
	if err := r.Get(ctx, types.NamespacedName{Name: ragSourceName, Namespace: namespace}, existing); err != nil {
		return false
	}
	if !resumeSpecCurrent(existing.Spec, hash, scope) || existing.Spec.EmbeddingModelRef != embeddingModelRef {
		return false
	}
	if !r.NATS.Configured() {
		return true
	}
	return resumeRecordPresent(r.NATS.In(scope.Namespace), scope)
}

// resumeKVReader reads one key of a NATS KV bucket (nil, nil when it is absent).
type resumeKVReader interface {
	GetKVValue(bucket, key string) ([]byte, error)
}

// resumeRecordPresent reports whether the crew's resume record exists in its bucket.
func resumeRecordPresent(kv resumeKVReader, scope crewscope.Scope) bool {
	value, err := kv.GetKVValue(resumeBucket(scope.Crew), scope.ResumeKey())
	return err == nil && len(value) > 0
}

// resumeSpecCurrent reports whether a resume RAGSource spec already matches the
// content hash and the scoped KV key.
func resumeSpecCurrent(spec kubemootv1alpha1.RAGSourceSpec, hash string, scope crewscope.Scope) bool {
	kv := spec.Source.NatsKV
	return kv != nil && kv.ContentHash == hash && kv.Key == scope.ResumeKey()
}

// resumeEmbeddingModel is the embedding model the crew's resume RAGSource uses: the model of a
// RAGSource a person made in the crew's namespace (or one the operator may copy from), else the
// installation's default embedding model. A RAGSource the operator generated never counts: it
// carries the model the installation named when it was made, so copying it would keep a model
// the installation has since changed. It reports false when there is no model to use.
func (r *AgentReconciler) resumeEmbeddingModel(ctx context.Context, coordinator *kubemootv1alpha1.Agent, crewName string) (string, bool) {
	embeddingModelRef := r.discoverEmbeddingModelRef(ctx, coordinator.Namespace)
	if embeddingModelRef == "" && r.ConfigCache != nil {
		embeddingModelRef = r.ConfigCache.GetEmbeddingModel()
	}
	if embeddingModelRef == "" {
		// Surfaced at Info (not debug): the resume pipeline cannot engage without an
		// embedding model, so this is an actionable "feature off" signal, not noise.
		log := logf.FromContext(ctx)
		log.Info("Resume RAGSource not created: no embedding model to use for the crew", "crew", crewName)
		return "", false
	}
	return embeddingModelRef, true
}

// compileCrewResumes lists the crew's tooler agents and builds one resume
// each (the coordinator itself is excluded - it is the selector, not a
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

	offersReaders, err := r.offersStoredResultReaders(ctx, coordinator.Namespace)
	if err != nil {
		return nil, fmt.Errorf("listing MCPServers for the crew resumes: %w", err)
	}

	var resumes []AgentResume
	for i := range agentList.Items {
		a := &agentList.Items[i]
		if a.Name == coordinator.Name || isCoordinator(a) || isTemplate(a) {
			continue
		}
		resume := buildAgentResume(a)
		resume.ReadsWorkspace = readsStoredResults(a, r.resolveWorkspace(ctx, a), offersReaders)
		resumes = append(resumes, resume)
	}
	sort.Slice(resumes, func(i, j int) bool { return resumes[i].Name < resumes[j].Name })
	return resumes, nil
}

// buildAgentResume projects an Agent spec into the resume the indexer embeds and
// the triage selector reads: the declarative fields (description, triage summary,
// keywords, tools, channels, domains, work, role). The agent's prompt text is left out: a
// long prompt buries the short statement of what the agent answers, so the
// embedding ranks by what the author declared the agent is for.
func buildAgentResume(agent *kubemootv1alpha1.Agent) AgentResume {
	role := agent.Spec.DiscussRole
	if role == "" {
		role = roleToolerResume
	}
	summary := agent.Spec.TriageSummary
	if summary == "" && agent.Annotations != nil {
		summary = agent.Annotations[triageSummaryAnno]
	}
	return AgentResume{
		Name:        agent.Name,
		Description: agent.Spec.Description,
		Keywords:    agent.Spec.DiscussKeywords,
		Tools:       agent.Spec.EnabledTools,
		Channels:    agent.Spec.DiscussChannels,
		Domains:     agent.Spec.Domains,
		Role:        role,
		Summary:     summary,
		Work:        agent.Spec.Work,
	}
}

// writeResumesToNATS stores the resume set as JSON in the shared NATS KV bucket,
// keyed <ns>.<crew>, and deletes the unscoped <crew> key it replaces. The indexer
// reads from here (RAGSource source type nats-kv).
// Returns true when written (or when NATS is not configured - a no-op build).
// When skills is empty the payload is byte-identical to the previous agent-only format.
func (r *AgentReconciler) writeResumesToNATS(ctx context.Context, scope crewscope.Scope, resumes []AgentResume, skills []SkillResume) bool {
	log := logf.FromContext(ctx)
	if !r.NATS.Configured() {
		return true
	}
	resumeJSON, err := marshalResumePayload(resumes, skills)
	if err != nil {
		log.Error(err, "Failed to marshal resumes for NATS KV")
		return false
	}
	if err := r.NATS.In(scope.Namespace).PutKVValue(resumeBucket(scope.Crew), scope.ResumeKey(), resumeJSON); err != nil {
		log.Error(err, "Failed to write resumes to NATS KV", "namespace", scope.Namespace, "crew", scope.Crew)
		return false
	}
	log.Info("Wrote crew resumes to NATS KV", "namespace", scope.Namespace, "crew", scope.Crew,
		"agents", len(resumes), "skills", len(skills))
	return true
}

// marshalResumePayload serializes agent resumes and (optionally) skill resumes
// into the NATS KV wire format. When skills is empty the output is IDENTICAL to
// json.Marshal(agents) so existing crews with no Skills see no wire-format change.
func marshalResumePayload(agents []AgentResume, skills []SkillResume) ([]byte, error) {
	if len(skills) == 0 {
		return json.Marshal(agents)
	}
	msgs := make([]json.RawMessage, 0, len(agents)+len(skills))
	for _, a := range agents {
		b, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, b)
	}
	for _, s := range skills {
		b, err := json.Marshal(s)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, b)
	}
	return json.Marshal(msgs)
}

// listCrewSkills returns a sorted SkillResume slice for the crew. Non-fatal:
// returns nil on any error so a missing Skill CRD never blocks resume sync.
func (r *AgentReconciler) listCrewSkills(ctx context.Context, coordinator *kubemootv1alpha1.Agent, crewName string) []SkillResume {
	log := logf.FromContext(ctx)
	skillList := &kubemootv1alpha1.SkillList{}
	listOpts := []client.ListOption{client.InNamespace(coordinator.Namespace)}
	if crewName != "" && crewName != coordinator.Namespace {
		listOpts = append(listOpts, client.MatchingLabels{labelCrew: crewName})
	}
	if err := r.List(ctx, skillList, listOpts...); err != nil {
		log.V(1).Info("listCrewSkills: list failed (Skill CRD may not be installed)", "error", err)
		return nil
	}
	skills := make([]SkillResume, 0, len(skillList.Items))
	for i := range skillList.Items {
		s := &skillList.Items[i]
		if !s.DeletionTimestamp.IsZero() {
			continue
		}
		skills = append(skills, SkillResume{
			Name:        s.Name,
			Description: s.Spec.Description,
			Kind:        "skill",
			Order:       s.Spec.Order,
		})
	}
	if len(skills) == 0 {
		return nil
	}
	sort.Slice(skills, func(i, j int) bool {
		if skills[i].Order != skills[j].Order {
			return skills[i].Order < skills[j].Order
		}
		return skills[i].Name < skills[j].Name
	})
	return skills
}

// discoverEmbeddingModelRef copies the embeddingModel of an existing RAGSource that is not one
// the operator generates, so the resume RAGSource embeds with the model the crew's own sources
// use. It skips resume sources and every RAGSource carrying the operator's generated labels (a
// tool index or a resume), whose model is the installation default as of when it was made. It tries
// the coordinator's namespace first, then each namespace Secrets may be replicated from (the
// operator's own plus the configured allowlist), since a crew namespace often has no RAGSources of
// its own. Other namespaces are never searched.
func (r *AgentReconciler) discoverEmbeddingModelRef(ctx context.Context, namespace string) string {
	searchOrder := []string{namespace}
	for _, ns := range allowedSecretSourceNamespaces() {
		if ns != namespace {
			searchOrder = append(searchOrder, ns)
		}
	}
	for _, ns := range searchOrder {
		ragList := &kubemootv1alpha1.RAGSourceList{}
		if err := r.List(ctx, ragList, client.InNamespace(ns)); err != nil {
			continue
		}
		for i := range ragList.Items {
			rag := &ragList.Items[i]
			if rag.Spec.Source.Type == kubemootv1alpha1.RAGSourceTypeNatsKV || hasGeneratedRAGSourceLabels(&rag.ObjectMeta) {
				continue // skip resume sources, and any RAGSource the operator generated
			}
			if rag.Spec.EmbeddingModelRef != "" {
				return rag.Spec.EmbeddingModelRef
			}
		}
	}
	return ""
}

// buildResumeRAGSourceSpec builds the per-crew resume RAGSource spec: a nats-kv
// source (the bucket/key written above, carrying the content hash) feeding the
// crew's own RAGSource via the discovered embeddingModel.
func buildResumeRAGSourceSpec(scope crewscope.Scope, contentHash string, embeddingModelRef string) kubemootv1alpha1.RAGSourceSpec {
	return kubemootv1alpha1.RAGSourceSpec{
		Source: kubemootv1alpha1.SourceConfig{
			Type: kubemootv1alpha1.RAGSourceTypeNatsKV,
			NatsKV: &kubemootv1alpha1.NatsKVSource{
				Bucket:      resumeBucket(scope.Crew),
				Key:         scope.ResumeKey(),
				ContentHash: contentHash,
			},
		},
		EmbeddingModelRef: embeddingModelRef,
		// One vector per resume: a resume must stay a single chunk so a top-K
		// search returns K DISTINCT agents (the query dedupes by agent_name).
		// A resume longer than the default chunk size would split, and several
		// chunks per agent would collapse K chunks to far fewer distinct agents.
		// A large chunk size keeps each resume atomic.
		Chunking: &kubemootv1alpha1.ChunkingConfig{ChunkSize: 20000, ChunkOverlap: 0},
	}
}

// createOrUpdateResumeRAGSource creates the resume RAGSource (owner-referenced to
// the coordinator so it cascades on crew teardown) or updates its spec in place.
// Returns true on success.
func (r *AgentReconciler) createOrUpdateResumeRAGSource(ctx context.Context, coordinator *kubemootv1alpha1.Agent,
	ragSourceName, crewName string, desiredSpec kubemootv1alpha1.RAGSourceSpec) bool {
	log := logf.FromContext(ctx)

	ragSource := &kubemootv1alpha1.RAGSource{}
	err := r.Get(ctx, types.NamespacedName{Name: ragSourceName, Namespace: coordinator.Namespace}, ragSource)
	notFound := apierrors.IsNotFound(err)
	if err != nil && !notFound {
		log.Error(err, "Failed to get resume RAGSource", "name", ragSourceName)
		return false
	}

	if notFound {
		ragSource = &kubemootv1alpha1.RAGSource{
			ObjectMeta: metav1.ObjectMeta{
				Name:      ragSourceName,
				Namespace: coordinator.Namespace,
				Labels: map[string]string{
					labelManagedBy: managedByValue,
					labelComponent: componentResumeRAG,
					labelCrew:      crewName,
				},
			},
			Spec: desiredSpec,
		}
		if err := controllerutil.SetControllerReference(coordinator, ragSource, r.Scheme); err != nil {
			log.Error(err, "Failed to set owner reference on resume RAGSource")
			return false
		}
		log.Info("Creating resume RAGSource", "name", ragSourceName)
		if err := r.Create(ctx, ragSource); err != nil {
			log.Error(err, "Failed to create resume RAGSource", "name", ragSourceName)
			return false
		}
		return true
	}

	changed, err := patchGeneratedRAGSource(ctx, r.Client, r.Recorder, coordinator, ragSource, func(spec *kubemootv1alpha1.RAGSourceSpec) {
		applyNatsKVSource(spec, desiredSpec.Source.NatsKV)
		applyEmbeddingModel(spec, desiredSpec.EmbeddingModelRef)
		applyChunkSizes(spec, desiredSpec.Chunking)
	})
	if err != nil {
		log.Error(err, "Failed to update resume RAGSource", "name", ragSourceName)
		return false
	}
	if changed {
		log.Info("Updated resume RAGSource to the desired spec", "name", ragSourceName)
	}
	return true
}

// resumeBucket is the crew's own resumes bucket in its namespace's account.
func resumeBucket(crew string) string { return bus.CrewAsset(bus.CrewResumesBase, crew) }
