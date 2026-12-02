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
	"fmt"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// crewRestrictionAdmits applies the crew's own narrowing rule to a person the report service's
// verifiers accepted, as the door does for an ask: a crew may only narrow who may use it. A crew
// that cannot be read, or whose rule cannot be checked here (an account restriction has no broker on
// the report service), refuses; it never admits.
func crewRestrictionAdmits(ctx context.Context, c client.Reader, name types.NamespacedName, id *identity.Identity) error {
	crew := &kubemootv1alpha1.Crew{}
	if err := c.Get(ctx, name, crew); err != nil {
		return fmt.Errorf("read the crew: %w", err)
	}
	rule := crew.Spec.Discussion
	if rule == nil || rule.RestrictTo == nil {
		return nil
	}
	ok, err := identity.Restrictor{}.Permits(ctx, id, &identity.Restriction{
		IssuerGroups: rule.RestrictTo.IssuerGroups, ConnectedAccount: rule.RestrictTo.ConnectedAccount,
	})
	if err != nil {
		return err
	}
	if !ok {
		return errForbidden
	}
	return nil
}
