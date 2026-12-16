/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The actions of a Recruitment's entries in the Moot store's audit trail, one per outcome.
const (
	ledgerRecruited          = "crew.recruited"
	ledgerFormed             = "crew.formed"
	ledgerRecruitmentRefused = "crew.recruitment-refused"
	ledgerRecruitRetired     = "crew.recruit-retired"
	ledgerRecruitPromoted    = "crew.recruit-promoted"
)

// The key of each id of a recruitment entry. The trail keeps ids and digests, never text.
const (
	ledgerKeyScope     = "scope:"
	ledgerKeySource    = "source:"
	ledgerKeyRequester = "requester-sha256:"
	ledgerKeyApprover  = "approver-sha256:"
	ledgerKeyMode      = "approval:"
	ledgerKeyReason    = "reason:"
)

func readyAction(scope kubemootv1alpha1.RecruitScope) string {
	if scope == kubemootv1alpha1.RecruitScopeCrew {
		return ledgerFormed
	}
	return ledgerRecruited
}

// outcomeAction is the entry a final phase writes.
func outcomeAction(phase kubemootv1alpha1.RecruitmentPhase) string {
	switch phase {
	case kubemootv1alpha1.RecruitmentRetired:
		return ledgerRecruitRetired
	case kubemootv1alpha1.RecruitmentPromoted:
		return ledgerRecruitPromoted
	}
	return ledgerRecruitmentRefused
}

// recruitEntry is the ids of one entry: the crew, what was asked for, the digest of the purpose and of the
// requester, the approver's digest and the approval mode when there was one, and the reason.
func recruitEntry(rec *kubemootv1alpha1.Recruitment, mode kubemootv1alpha1.FormationApproval, reason string) []string {
	source := rec.Spec.Definition
	for _, t := range rec.Spec.Templates {
		source += t + ","
	}
	ids := []string{
		ledgerKeyCrew + rec.Spec.Crew,
		ledgerKeyScope + string(rec.Spec.Scope),
		ledgerKeySource + source,
		ledgerKeyPurpose + kubemootv1alpha1.Digest(rec.Spec.Purpose),
		ledgerKeyRequester + rec.Spec.RequesterHash,
		ledgerKeyReason + reason,
	}
	if mode != "" {
		ids = append(ids, ledgerKeyMode+string(mode))
	}
	if d := rec.Status.Decision; d != nil {
		ids = append(ids, ledgerKeyApprover+d.ApproverHash)
	}
	return ids
}

// record writes the entry. A failed write is logged and not retried: the audit trail is best effort and the
// outcome does not wait on it.
func (r *RecruitmentReconciler) record(ctx context.Context, rec *kubemootv1alpha1.Recruitment, action, reason string) {
	store := r.Ledger.of(rec.Namespace)
	if store == nil {
		return
	}
	mode := kubemootv1alpha1.FormationApproval("")
	if moot, err := r.moot(ctx, rec); err == nil && moot != nil {
		mode = moot.EffectiveCrews().Approval
	}
	if err := store.AppendAudit(ctx, "", action, recruitEntry(rec, mode, reason)); err != nil {
		logf.FromContext(ctx).Error(err, "Could not write the recruitment's ledger entry", "recruitment", rec.Name, "action", action)
	}
}

func withoutOwner(refs []metav1.OwnerReference, uid types.UID) []metav1.OwnerReference {
	out := make([]metav1.OwnerReference, 0, len(refs))
	for _, ref := range refs {
		if ref.UID != uid {
			out = append(out, ref)
		}
	}
	return out
}
