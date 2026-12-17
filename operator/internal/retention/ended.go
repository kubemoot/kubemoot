/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package retention

import (
	"context"
	"errors"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// MarkConversationsEnded records on the Recruitments of the namespace that belong to the conversations that their
// conversations ended, so the recruits retire by that state. A conversation with no Recruitment changes nothing.
func MarkConversationsEnded(ctx context.Context, c client.Client, namespace string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	list := &kubemootv1alpha1.RecruitmentList{}
	if err := c.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return err
	}
	var errs []error
	for i := range list.Items {
		rec := &list.Items[i]
		if rec.Status.ConversationEnded || !slices.Contains(ids, rec.Spec.ConversationID) {
			continue
		}
		orig := rec.DeepCopy()
		rec.Status.ConversationEnded = true
		errs = append(errs, client.IgnoreNotFound(c.Status().Patch(ctx, rec, client.MergeFrom(orig))))
	}
	return errors.Join(errs...)
}
