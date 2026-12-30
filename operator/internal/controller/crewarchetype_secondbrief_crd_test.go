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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// These specs run against the real CRD in envtest: a question has at most one second brief.
var _ = Describe("CrewArchetype spec.secondBrief", func() {
	ctx := context.Background()

	create := func(name string, rounds int64) error {
		u := &unstructured.Unstructured{Object: map[string]any{tierCRDSpec: map[string]any{
			sigPhases:     []any{map[string]any{sigFieldName: "triaging"}},
			"secondBrief": map[string]any{"maxRounds": rounds},
		}}}
		u.SetGroupVersionKind(schema.GroupVersionKind{Group: tierCRDGroup, Version: sigCRDVersion, Kind: "CrewArchetype"})
		u.SetName(name)
		err := k8sClient.Create(ctx, u)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
		}
		return err
	}

	It("accepts no second brief and one", func() {
		Expect(create("second-brief-off", 0)).To(Succeed())
		Expect(create("second-brief-one", 1)).To(Succeed())
	})

	It("refuses more than one and fewer than none", func() {
		for name, rounds := range map[string]int64{"second-brief-two": 2, "second-brief-negative": -1} {
			err := create(name, rounds)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%s: %v", name, err)
		}
	})
})
