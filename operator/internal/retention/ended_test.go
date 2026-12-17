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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func recruitmentOf(name, conversation string) *kubemootv1alpha1.Recruitment {
	return &kubemootv1alpha1.Recruitment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns"},
		Spec: kubemootv1alpha1.RecruitmentSpec{ConversationID: conversation}}
}

func TestMarkConversationsEndedMarksOnlyTheRecruitmentsOfThoseConversations(t *testing.T) {
	s := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithStatusSubresource(&kubemootv1alpha1.Recruitment{}).
		WithObjects(recruitmentOf("gone", "c1"), recruitmentOf("kept", "c2")).Build()
	if err := MarkConversationsEnded(context.Background(), c, "ns", []string{"c1", "c9"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"gone": true, "kept": false} {
		got := &kubemootv1alpha1.Recruitment{}
		if err := c.Get(context.Background(), types.NamespacedName{Namespace: "ns", Name: name}, got); err != nil {
			t.Fatal(err)
		}
		if got.Status.ConversationEnded != want {
			t.Errorf("%s ended %v, want %v", name, got.Status.ConversationEnded, want)
		}
	}
	if err := MarkConversationsEnded(context.Background(), c, "ns", nil); err != nil {
		t.Errorf("no ids: %v", err)
	}
}
